// SPDX-License-Identifier: AGPL-3.0-or-later

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/1kaius1/Sparky/internal/db"
	"github.com/1kaius1/Sparky/internal/engineprovision"
	"github.com/1kaius1/Sparky/internal/events"
	"github.com/1kaius1/Sparky/internal/inventory"
	"github.com/1kaius1/Sparky/internal/lifecycle"
	"github.com/1kaius1/Sparky/internal/nodes"
	"github.com/1kaius1/Sparky/internal/profiles"
	"github.com/1kaius1/Sparky/internal/rbac"
	"github.com/1kaius1/Sparky/internal/session"
	"github.com/1kaius1/Sparky/internal/transfers"
)

func testLogger() *log.Logger {
	return log.New(io.Discard, "", 0)
}

// fakeNodeLister implements nodeLister for tests without a real
// nodes.Service/Postgres.
type fakeNodeLister struct {
	nodes []*db.Node
	err   error
}

func (f *fakeNodeLister) ListNodes(context.Context) ([]*db.Node, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.nodes, nil
}

// fakeNodeRegistrar implements nodeRegistrar for tests, recording every
// call.
type fakeNodeRegistrar struct {
	node        *db.Node
	bearerToken string
	err         error
	calls       []registerCall

	getNode         *db.Node
	getNodeErr      error
	interfaces      []*db.NodeNetworkInterface
	rescanErr       error
	rescanCalls     []string
	setDefaultErr   error
	setDefaultCalls []string
	setCommentErr   error
	setCommentCalls []string

	setMemoryReservedErr   error
	setMemoryReservedCalls []setMemoryReservedCall
}

type setMemoryReservedCall struct {
	nodeID string
	gb     float64
}

type registerCall struct {
	actor  rbac.Actor
	params nodes.RegisterNodeParams
}

func (f *fakeNodeRegistrar) RegisterNode(_ context.Context, actor rbac.Actor, params nodes.RegisterNodeParams) (*db.Node, string, error) {
	if f.err != nil {
		return nil, "", f.err
	}
	f.calls = append(f.calls, registerCall{actor, params})
	node := f.node
	if node == nil {
		node = &db.Node{Name: params.Name}
	}
	return node, f.bearerToken, nil
}

func (f *fakeNodeRegistrar) GetNode(context.Context, string) (*db.Node, error) {
	if f.getNodeErr != nil {
		return nil, f.getNodeErr
	}
	if f.getNode == nil {
		return nil, db.ErrNodeNotFound
	}
	return f.getNode, nil
}

func (f *fakeNodeRegistrar) ListInterfaces(context.Context, string) ([]*db.NodeNetworkInterface, error) {
	return f.interfaces, nil
}

func (f *fakeNodeRegistrar) RescanInterfaces(_ context.Context, _ rbac.Actor, nodeID string) error {
	f.rescanCalls = append(f.rescanCalls, nodeID)
	return f.rescanErr
}

func (f *fakeNodeRegistrar) SetDefaultTransferInterface(_ context.Context, _ rbac.Actor, nodeID, name string) error {
	f.setDefaultCalls = append(f.setDefaultCalls, nodeID+"|"+name)
	return f.setDefaultErr
}

func (f *fakeNodeRegistrar) SetComment(_ context.Context, _ rbac.Actor, nodeID, comment string) error {
	f.setCommentCalls = append(f.setCommentCalls, nodeID+"|"+comment)
	return f.setCommentErr
}

func (f *fakeNodeRegistrar) SetMemoryReservedGB(_ context.Context, _ rbac.Actor, nodeID string, gb float64) error {
	f.setMemoryReservedCalls = append(f.setMemoryReservedCalls, setMemoryReservedCall{nodeID, gb})
	return f.setMemoryReservedErr
}

// fakeProfileLister implements profileLister for tests.
type fakeProfileLister struct {
	profiles []*db.Profile
	err      error
}

func (f *fakeProfileLister) ListProfiles(context.Context) ([]*db.Profile, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.profiles, nil
}

// fakeProfileEditor implements profileEditor for tests, recording every
// call.
type fakeProfileEditor struct {
	getResult *db.Profile
	getErr    error

	createErr error
	updateErr error
	deleteErr error
	created   []profiles.CreateParams
	updated   []profiles.UpdateParams
	deletedID string

	canSetImage    bool
	canSetImageErr error
	defaultImage   string
	defaultImgErr  error
}

func (f *fakeProfileEditor) CreateProfile(_ context.Context, _ rbac.Actor, params profiles.CreateParams) (*db.Profile, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.created = append(f.created, params)
	return &db.Profile{ID: "profile-1", Name: params.Name}, nil
}

func (f *fakeProfileEditor) UpdateProfile(_ context.Context, _ rbac.Actor, params profiles.UpdateParams) (*db.Profile, error) {
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	f.updated = append(f.updated, params)
	return &db.Profile{ID: params.ID, Name: params.Name}, nil
}

func (f *fakeProfileEditor) GetProfile(_ context.Context, _ string) (*db.Profile, error) {
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.getResult, nil
}

func (f *fakeProfileEditor) DeleteProfile(_ context.Context, _ rbac.Actor, id string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deletedID = id
	return nil
}

func (f *fakeProfileEditor) CanSetProfileImage(context.Context, rbac.Actor) (bool, error) {
	return f.canSetImage, f.canSetImageErr
}

func (f *fakeProfileEditor) DefaultImageFor(db.ProfileEngineType) (string, error) {
	return f.defaultImage, f.defaultImgErr
}

// fakeInstanceLister implements instanceLister for tests.
type fakeInstanceLister struct {
	instances []*db.RunningInstance
	err       error
}

func (f *fakeInstanceLister) ListInstances(context.Context) ([]*db.RunningInstance, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.instances, nil
}

// fakeInstanceLauncher implements instanceLauncher for tests, recording
// every call.
type fakeInstanceLauncher struct {
	loadErr   error
	unloadErr error
	loaded    []string // profile IDs
	unloaded  []string // instance IDs
}

func (f *fakeInstanceLauncher) LoadInstance(_ context.Context, _ rbac.Actor, params lifecycle.LoadParams) (*db.RunningInstance, error) {
	if f.loadErr != nil {
		return nil, f.loadErr
	}
	f.loaded = append(f.loaded, params.ProfileID)
	return &db.RunningInstance{ID: "instance-1", ProfileID: params.ProfileID, Status: db.RunningInstanceStatusStarting}, nil
}

func (f *fakeInstanceLauncher) UnloadInstance(_ context.Context, _ rbac.Actor, instanceID string) (*db.RunningInstance, error) {
	if f.unloadErr != nil {
		return nil, f.unloadErr
	}
	f.unloaded = append(f.unloaded, instanceID)
	return &db.RunningInstance{ID: instanceID, Status: db.RunningInstanceStatusStopping}, nil
}

// fakeTransferLister implements transferLister for tests.
type fakeTransferLister struct {
	transfers []*db.ModelTransfer
	err       error
}

func (f *fakeTransferLister) ListTransfers(context.Context) ([]*db.ModelTransfer, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.transfers, nil
}

// fakeTransferInitiator implements transferInitiator for tests - a
// distinct fake from fakeTransferLister, same "same value, multiple
// interfaces in production, distinct fakes in tests" pattern as
// fakeEngineProvisioner/fakeEngineTransferLister.
type fakeTransferInitiator struct {
	permitted    bool
	permittedErr error
	transfer     *db.ModelTransfer
	err          error
	calls        []transferInitiateCall

	retryCalls  []string
	retryErr    error
	cancelCalls []string
	cancelErr   error

	checkID     string
	checkErr    error
	checkCalls  []string
	checkResult *transfers.ConnectivityResult
	checkKnown  bool
}

func (f *fakeTransferInitiator) CancelTransfer(_ context.Context, _ rbac.Actor, id string) error {
	f.cancelCalls = append(f.cancelCalls, id)
	return f.cancelErr
}

func (f *fakeTransferInitiator) RetryTransfer(_ context.Context, _ rbac.Actor, id string) (*db.ModelTransfer, error) {
	f.retryCalls = append(f.retryCalls, id)
	if f.retryErr != nil {
		return nil, f.retryErr
	}
	return &db.ModelTransfer{ID: "new-" + id}, nil
}

func (f *fakeTransferInitiator) CheckConnectivity(_ context.Context, _ rbac.Actor, dest, src, iface string) (string, error) {
	f.checkCalls = append(f.checkCalls, dest+"|"+src+"|"+iface)
	return f.checkID, f.checkErr
}

func (f *fakeTransferInitiator) GetConnectivityResult(string) (*transfers.ConnectivityResult, bool) {
	return f.checkResult, f.checkKnown
}

type transferInitiateCall struct {
	actor  rbac.Actor
	params transfers.InitiateTransferParams
}

func (f *fakeTransferInitiator) CanInitiateTransfer(context.Context, rbac.Actor) (bool, error) {
	if f.permittedErr != nil {
		return false, f.permittedErr
	}
	return f.permitted, nil
}

func (f *fakeTransferInitiator) InitiateTransfer(_ context.Context, actor rbac.Actor, params transfers.InitiateTransferParams) (*db.ModelTransfer, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.calls = append(f.calls, transferInitiateCall{actor, params})
	transfer := f.transfer
	if transfer == nil {
		transfer = &db.ModelTransfer{DestNodeID: params.DestNodeID, ModelRef: params.ModelRef}
	}
	return transfer, nil
}

// fakeEngineTransferLister implements engineTransferLister for tests.
type fakeEngineTransferLister struct {
	transfers []*db.EngineTransfer
	err       error
}

func (f *fakeEngineTransferLister) ListEngineTransfers(context.Context) ([]*db.EngineTransfer, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.transfers, nil
}

// fakeEngineInventoryLister implements engineInventoryLister for tests.
type fakeEngineInventoryLister struct {
	entries []*db.NodeEngineInventory
	err     error
}

func (f *fakeEngineInventoryLister) ListNodeEngineInventory(context.Context) ([]*db.NodeEngineInventory, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.entries, nil
}

// fakeInventoryLister implements inventoryLister for tests.
type fakeInventoryLister struct {
	groups    []inventory.Group
	groupsErr error
	simple    []inventory.SimpleRow
	simpleErr error

	canDelete    bool
	deleteErr    error
	deleteCalled []string

	byNode    map[string][]*db.NodeModelInventory
	byNodeErr error

	// deleteStates maps "nodeID|modelRef" to {state, reason}.
	deleteStates map[string][2]string

	// Scan and import (inventory_scan_test.go has the methods).
	canImport       bool
	startScanErr    error
	startedNodes    []string
	scanView        *inventory.ScanView
	scanViewErr     error
	importErr       error
	importFailures  []inventory.ImportFailure
	importedItems   []inventory.ImportItem
	importedScanIDs []string
}

// fakeSizeEstimator implements sizeEstimator for tests.
type fakeSizeEstimator struct {
	size  int64
	err   error
	calls []string
}

func (f *fakeSizeEstimator) EstimateSize(_ context.Context, ref, quant string) (int64, error) {
	f.calls = append(f.calls, ref+"|"+quant)
	return f.size, f.err
}

func (f *fakeInventoryLister) DeleteState(nodeID, modelRef, quantization string, format db.ModelFormat) (string, string) {
	if st, ok := f.deleteStates[nodeID+"|"+modelRef]; ok {
		return st[0], st[1]
	}
	return "", ""
}

func (f *fakeInventoryLister) ListByNode(_ context.Context, nodeID string) ([]*db.NodeModelInventory, error) {
	return f.byNode[nodeID], f.byNodeErr
}

func (f *fakeInventoryLister) CanDelete(context.Context, rbac.Actor) (bool, error) {
	return f.canDelete, nil
}

func (f *fakeInventoryLister) Delete(_ context.Context, _ rbac.Actor, nodeID, modelRef, quantization string, format db.ModelFormat) error {
	f.deleteCalled = append(f.deleteCalled, nodeID+"|"+modelRef+"|"+quantization+"|"+string(format))
	return f.deleteErr
}

func (f *fakeInventoryLister) ListGrouped(context.Context) ([]inventory.Group, error) {
	if f.groupsErr != nil {
		return nil, f.groupsErr
	}
	return f.groups, nil
}

func (f *fakeInventoryLister) ListGroupedSimple(context.Context) ([]inventory.SimpleRow, error) {
	if f.simpleErr != nil {
		return nil, f.simpleErr
	}
	return f.simple, nil
}

// fakeEngineProvisioner implements engineProvisioner for tests, recording
// every call.
type fakeEngineProvisioner struct {
	transfer *db.EngineTransfer
	err      error
	calls    []engineProvisionCall
}

type engineProvisionCall struct {
	actor  rbac.Actor
	params engineprovision.ProvisionEngineParams
}

func (f *fakeEngineProvisioner) ProvisionEngine(_ context.Context, actor rbac.Actor, params engineprovision.ProvisionEngineParams) (*db.EngineTransfer, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.calls = append(f.calls, engineProvisionCall{actor, params})
	transfer := f.transfer
	if transfer == nil {
		transfer = &db.EngineTransfer{DestNodeID: params.DestNodeID, EngineType: params.EngineType, Version: params.Version}
	}
	return transfer, nil
}

// fakeUserLister implements userLister for tests.
type fakeUserLister struct {
	byID    map[string]*db.User
	users   []*db.User
	findErr error
	listErr error
}

func newFakeUserLister() *fakeUserLister {
	return &fakeUserLister{byID: make(map[string]*db.User)}
}

func (f *fakeUserLister) FindByID(_ context.Context, id string) (*db.User, error) {
	if f.findErr != nil {
		return nil, f.findErr
	}
	if u, ok := f.byID[id]; ok {
		return u, nil
	}
	return nil, db.ErrUserNotFound
}

func (f *fakeUserLister) List(context.Context) ([]*db.User, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.users, nil
}

// fakeAuditLister implements auditLister for tests.
type fakeAuditLister struct {
	records []*db.AuditRecord
	err     error
}

func (f *fakeAuditLister) List(context.Context, rbac.Actor) ([]*db.AuditRecord, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.records, nil
}

// fakeUserRoster implements userRoster for tests.
type fakeUserRoster struct {
	users []*db.User
	err   error
}

func (f *fakeUserRoster) ListUsers(context.Context, rbac.Actor) ([]*db.User, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.users, nil
}

// fakeUserElevator implements userElevator for tests, recording every
// call.
type fakeUserElevator struct {
	err   error
	calls []elevateCall
}

type elevateCall struct {
	actor        rbac.Actor
	targetUserID string
	toTier       db.Tier
}

func (f *fakeUserElevator) ElevateTier(_ context.Context, actor rbac.Actor, targetUserID string, toTier db.Tier) error {
	if f.err != nil {
		return f.err
	}
	f.calls = append(f.calls, elevateCall{actor, targetUserID, toTier})
	return nil
}

// fakeCapabilityGranter implements capabilityGranter for tests.
type fakeCapabilityGranter struct {
	grants  map[string]map[db.Capability]bool
	listErr error
	setErr  error

	setCalls []setCapabilityGrantsCall
}

type setCapabilityGrantsCall struct {
	actor        rbac.Actor
	targetUserID string
	granted      map[db.Capability]bool
}

func (f *fakeCapabilityGranter) ListCapabilityGrants(context.Context, rbac.Actor) (map[string]map[db.Capability]bool, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.grants, nil
}

func (f *fakeCapabilityGranter) SetCapabilityGrants(_ context.Context, actor rbac.Actor, targetUserID string, granted map[db.Capability]bool) error {
	if f.setErr != nil {
		return f.setErr
	}
	f.setCalls = append(f.setCalls, setCapabilityGrantsCall{actor, targetUserID, granted})
	return nil
}

// fakeLocalAccountManager implements localAccountManager for tests.
type fakeLocalAccountManager struct {
	createErr error
	resetErr  error
	created   *db.User

	createCalls []createLocalAccountCall
	resetCalls  []resetLocalAccountPasswordCall
}

type createLocalAccountCall struct {
	actor       rbac.Actor
	username    string
	password    string
	displayName string
	tier        db.Tier
}

type resetLocalAccountPasswordCall struct {
	actor        rbac.Actor
	targetUserID string
	newPassword  string
}

func (f *fakeLocalAccountManager) CreateLocalAccount(_ context.Context, actor rbac.Actor, username, password, displayName string, tier db.Tier) (*db.User, error) {
	if f.createErr != nil {
		return nil, f.createErr
	}
	f.createCalls = append(f.createCalls, createLocalAccountCall{actor, username, password, displayName, tier})
	if f.created != nil {
		return f.created, nil
	}
	return &db.User{ID: "new-local-user", LocalUsername: &username, DisplayName: displayName, Tier: tier}, nil
}

func (f *fakeLocalAccountManager) ResetLocalAccountPassword(_ context.Context, actor rbac.Actor, targetUserID, newPassword string) error {
	if f.resetErr != nil {
		return f.resetErr
	}
	f.resetCalls = append(f.resetCalls, resetLocalAccountPasswordCall{actor, targetUserID, newPassword})
	return nil
}

// fakeSelfAccountManager implements selfAccountManager for tests.
type fakeSelfAccountManager struct {
	updateDisplayNameErr error
	changePasswordErr    error
	updateThemeErr       error

	updateDisplayNameCalls []updateDisplayNameCall
	changePasswordCalls    []changePasswordCall
	updateThemeCalls       []updateThemeCall
}

type updateDisplayNameCall struct {
	actor       rbac.Actor
	displayName string
}

type changePasswordCall struct {
	actor           rbac.Actor
	currentPassword string
	newPassword     string
}

type updateThemeCall struct {
	actor         rbac.Actor
	preset        *db.ThemePreset
	customColors  map[string]string
	statusPalette *db.ThemeStatusPalette
}

func (f *fakeSelfAccountManager) UpdateDisplayName(_ context.Context, actor rbac.Actor, displayName string) error {
	if f.updateDisplayNameErr != nil {
		return f.updateDisplayNameErr
	}
	f.updateDisplayNameCalls = append(f.updateDisplayNameCalls, updateDisplayNameCall{actor, displayName})
	return nil
}

func (f *fakeSelfAccountManager) UpdateOwnTheme(_ context.Context, actor rbac.Actor, preset *db.ThemePreset, customColors map[string]string, statusPalette *db.ThemeStatusPalette) error {
	if f.updateThemeErr != nil {
		return f.updateThemeErr
	}
	f.updateThemeCalls = append(f.updateThemeCalls, updateThemeCall{actor, preset, customColors, statusPalette})
	return nil
}

func (f *fakeSelfAccountManager) ChangeOwnPassword(_ context.Context, actor rbac.Actor, currentPassword, newPassword string) error {
	if f.changePasswordErr != nil {
		return f.changePasswordErr
	}
	f.changePasswordCalls = append(f.changePasswordCalls, changePasswordCall{actor, currentPassword, newPassword})
	return nil
}

// fakeSettingsViewer implements settingsViewer for tests.
type fakeSettingsViewer struct {
	metricsExport *db.MetricsExportConfig
	auditSettings *db.AuditSettings
	themeSettings *db.ThemeSettings
	err           error

	updateDefaultThemeErr   error
	updateDefaultThemeCalls []updateDefaultThemeCall
}

type updateDefaultThemeCall struct {
	actor         rbac.Actor
	preset        db.ThemePreset
	customColors  map[string]string
	statusPalette *db.ThemeStatusPalette
}

func (f *fakeSettingsViewer) Get(context.Context, rbac.Actor) (*db.MetricsExportConfig, *db.AuditSettings, *db.ThemeSettings, error) {
	if f.err != nil {
		return nil, nil, nil, f.err
	}
	themeSettings := f.themeSettings
	if themeSettings == nil {
		themeSettings = &db.ThemeSettings{DefaultTheme: db.ThemePresetCarbonDark, DefaultCustomColors: []byte(`{}`)}
	}
	return f.metricsExport, f.auditSettings, themeSettings, nil
}

func (f *fakeSettingsViewer) UpdateDefaultTheme(_ context.Context, actor rbac.Actor, preset db.ThemePreset, customColors map[string]string, statusPalette *db.ThemeStatusPalette) error {
	if f.updateDefaultThemeErr != nil {
		return f.updateDefaultThemeErr
	}
	f.updateDefaultThemeCalls = append(f.updateDefaultThemeCalls, updateDefaultThemeCall{actor, preset, customColors, statusPalette})
	return nil
}

// fakeThemeSettingsReader implements themeSettingsReader for tests - the
// ungated per-viewer theme-resolution read (render.go's resolveTheme),
// distinct from fakeSettingsViewer's own Admin-gated Get.
type fakeThemeSettingsReader struct {
	settings *db.ThemeSettings
	err      error
}

func (f *fakeThemeSettingsReader) Get(context.Context) (*db.ThemeSettings, error) {
	if f.err != nil {
		return nil, f.err
	}
	if f.settings != nil {
		return f.settings, nil
	}
	return &db.ThemeSettings{DefaultTheme: db.ThemePresetCarbonDark, DefaultCustomColors: []byte(`{}`)}, nil
}

// fakeMetricsLister implements metricsLister for tests.
type fakeMetricsLister struct {
	latestByNode    []*db.Metric
	latestByNodeErr error
	recent          []*db.Metric
	recentErr       error

	latestGPUByNode    []*db.GPUMetric
	latestGPUByNodeErr error
	recentGPU          []*db.GPUMetric
	recentGPUErr       error
}

func (f *fakeMetricsLister) ListLatestByNode(context.Context) ([]*db.Metric, error) {
	if f.latestByNodeErr != nil {
		return nil, f.latestByNodeErr
	}
	return f.latestByNode, nil
}

func (f *fakeMetricsLister) ListRecent(context.Context) ([]*db.Metric, error) {
	if f.recentErr != nil {
		return nil, f.recentErr
	}
	return f.recent, nil
}

func (f *fakeMetricsLister) ListLatestGPUByNode(context.Context) ([]*db.GPUMetric, error) {
	if f.latestGPUByNodeErr != nil {
		return nil, f.latestGPUByNodeErr
	}
	return f.latestGPUByNode, nil
}

func (f *fakeMetricsLister) ListRecentGPU(context.Context) ([]*db.GPUMetric, error) {
	if f.recentGPUErr != nil {
		return nil, f.recentGPUErr
	}
	return f.recentGPU, nil
}

// newAuthenticatedRequest builds a GET request carrying a valid session
// cookie for userID, so RequireSession-gated handlers can be exercised
// directly (via httptest.NewRecorder + api.Router()) without a full
// login round trip.
func newAuthenticatedRequest(t *testing.T, method, target, userID string) *http.Request {
	t.Helper()
	cookieValue, err := session.Sign(testSessionSecret, session.New(userID, sessionDuration))
	if err != nil {
		t.Fatalf("session.Sign() error: %v", err)
	}
	req := httptest.NewRequest(method, target, nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookieValue})
	return req
}

func newTestDashboardAPI(t *testing.T, nodes *fakeNodeLister, profiles *fakeProfileLister, instances *fakeInstanceLister, transfers *fakeTransferLister) *API {
	t.Helper()
	return newTestDashboardAPIWithAdmin(t, nodes, profiles, instances, transfers, newFakeUserLister(), &fakeAuditLister{})
}

func newTestDashboardAPIWithAdmin(t *testing.T, nodes *fakeNodeLister, profiles *fakeProfileLister, instances *fakeInstanceLister, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister) *API {
	t.Helper()
	return newTestDashboardAPIWithRoster(t, nodes, profiles, instances, transfers, users, auditLog, &fakeUserRoster{})
}

// newTestDashboardAPIWithRoster adds control over userRoster (the Users &
// permissions page's RBAC-gated roster read) on top of
// newTestDashboardAPIWithAdmin's parameters - kept separate rather than
// widening that function's own signature, so the existing eleven
// newTestDashboardAPI/newTestDashboardAPIWithAdmin call sites (none of
// which touch the Users page) don't need updating.
func newTestDashboardAPIWithRoster(t *testing.T, nodes *fakeNodeLister, profiles *fakeProfileLister, instances *fakeInstanceLister, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister, roster *fakeUserRoster) *API {
	t.Helper()
	return newTestDashboardAPIWithSettings(t, nodes, profiles, instances, transfers, users, auditLog, roster, &fakeSettingsViewer{})
}

// newTestDashboardAPIWithRosterAndCapabilities adds control over
// capabilityGranter (the Users & permissions page's capability
// grant/revoke form) on top of newTestDashboardAPIWithRoster's
// parameters - kept separate rather than widening that function's own
// signature, same reasoning as newTestDashboardAPIWithRoster's own doc
// comment.
func newTestDashboardAPIWithRosterAndCapabilities(t *testing.T, nodes *fakeNodeLister, profiles *fakeProfileLister, instances *fakeInstanceLister, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister, roster *fakeUserRoster, capabilities *fakeCapabilityGranter) *API {
	t.Helper()
	return newTestDashboardAPIWithCapabilities(t, nodes, &fakeNodeRegistrar{}, profiles, &fakeProfileEditor{}, instances, &fakeInstanceLauncher{}, transfers, users, auditLog, roster, &fakeUserElevator{}, capabilities, &fakeSettingsViewer{}, &fakeMetricsLister{}, events.NewBroker(), &fakeEngineProvisioner{}, &fakeEngineTransferLister{}, &fakeEngineInventoryLister{}, &fakeInventoryLister{})
}

// newTestDashboardAPIWithSettings is the innermost test constructor,
// adding control over settingsViewer (the Settings page's RBAC-gated
// config read) on top of newTestDashboardAPIWithRoster's parameters -
// same reasoning as that function's own doc comment: kept separate so
// the existing Users-page test call sites don't need updating either.
// newTestDashboardAPIWithSettings adds control over settingsViewer (the
// Settings page's RBAC-gated config read) on top of
// newTestDashboardAPIWithRoster's parameters - same reasoning as that
// function's own doc comment: kept separate so existing Users-page test
// call sites don't need updating either.
func newTestDashboardAPIWithSettings(t *testing.T, nodes *fakeNodeLister, profiles *fakeProfileLister, instances *fakeInstanceLister, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister, roster *fakeUserRoster, settingsSvc *fakeSettingsViewer) *API {
	t.Helper()
	return newTestDashboardAPIWithMetrics(t, nodes, profiles, instances, transfers, users, auditLog, roster, settingsSvc, &fakeMetricsLister{})
}

// newTestDashboardAPIWithMetrics adds control over metricsLister (the
// Metrics page's unguarded read) on top of
// newTestDashboardAPIWithSettings's parameters - same "kept separate"
// reasoning as that function's own doc comment.
func newTestDashboardAPIWithMetrics(t *testing.T, nodes *fakeNodeLister, profiles *fakeProfileLister, instances *fakeInstanceLister, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister, roster *fakeUserRoster, settingsSvc *fakeSettingsViewer, metricsSvc *fakeMetricsLister) *API {
	t.Helper()
	return newTestDashboardAPIWithElevator(t, nodes, profiles, instances, transfers, users, auditLog, roster, &fakeUserElevator{}, settingsSvc, metricsSvc)
}

// newTestDashboardAPIWithElevator adds control over userElevator (the
// Users & permissions page's tier-change form) on top of
// newTestDashboardAPIWithMetrics's parameters - same "kept separate"
// reasoning as that function's own doc comment.
func newTestDashboardAPIWithElevator(t *testing.T, nodes *fakeNodeLister, profiles *fakeProfileLister, instances *fakeInstanceLister, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister, roster *fakeUserRoster, elevator *fakeUserElevator, settingsSvc *fakeSettingsViewer, metricsSvc *fakeMetricsLister) *API {
	t.Helper()
	return newTestDashboardAPIWithRegistrar(t, nodes, &fakeNodeRegistrar{}, profiles, instances, transfers, users, auditLog, roster, elevator, settingsSvc, metricsSvc)
}

// newTestDashboardAPIWithRegistrar is the innermost test constructor,
// adding control over nodeRegistrar (the Nodes page's registration form)
// on top of newTestDashboardAPIWithElevator's parameters - same "kept
// separate" reasoning as that function's own doc comment.
// newTestDashboardAPIWithRegistrar adds control over nodeRegistrar (the
// Nodes page's registration form) on top of
// newTestDashboardAPIWithElevator's parameters - same "kept separate"
// reasoning as that function's own doc comment.
func newTestDashboardAPIWithRegistrar(t *testing.T, nodeList *fakeNodeLister, registrar *fakeNodeRegistrar, profileList *fakeProfileLister, instances *fakeInstanceLister, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister, roster *fakeUserRoster, elevator *fakeUserElevator, settingsSvc *fakeSettingsViewer, metricsSvc *fakeMetricsLister) *API {
	t.Helper()
	return newTestDashboardAPIWithProfileEditor(t, nodeList, registrar, profileList, &fakeProfileEditor{}, instances, transfers, users, auditLog, roster, elevator, settingsSvc, metricsSvc)
}

// newTestDashboardAPIWithProfileEditor is the innermost test
// constructor, adding control over profileEditor (the Model profiles
// page's create/edit form) on top of newTestDashboardAPIWithRegistrar's
// parameters - same "kept separate" reasoning as that function's own doc
// comment.
func newTestDashboardAPIWithProfileEditor(t *testing.T, nodeList *fakeNodeLister, registrar *fakeNodeRegistrar, profileList *fakeProfileLister, profileEditorFake *fakeProfileEditor, instances *fakeInstanceLister, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister, roster *fakeUserRoster, elevator *fakeUserElevator, settingsSvc *fakeSettingsViewer, metricsSvc *fakeMetricsLister) *API {
	t.Helper()
	return newTestDashboardAPIWithLauncher(t, nodeList, registrar, profileList, profileEditorFake, instances, &fakeInstanceLauncher{}, transfers, users, auditLog, roster, elevator, settingsSvc, metricsSvc)
}

// newTestDashboardAPIWithLauncher adds control over instanceLauncher (the
// Model profiles page's Load/Unload controls, Dashboard UI Phase 11) on
// top of newTestDashboardAPIWithProfileEditor's parameters - same "kept
// separate" reasoning as that function's own doc comment.
func newTestDashboardAPIWithLauncher(t *testing.T, nodeList *fakeNodeLister, registrar *fakeNodeRegistrar, profileList *fakeProfileLister, profileEditorFake *fakeProfileEditor, instances *fakeInstanceLister, launcher *fakeInstanceLauncher, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister, roster *fakeUserRoster, elevator *fakeUserElevator, settingsSvc *fakeSettingsViewer, metricsSvc *fakeMetricsLister) *API {
	t.Helper()
	return newTestDashboardAPIWithEvents(t, nodeList, registrar, profileList, profileEditorFake, instances, launcher, transfers, users, auditLog, roster, elevator, settingsSvc, metricsSvc, events.NewBroker())
}

// newTestDashboardAPIWithEvents is the innermost test constructor, adding
// control over eventSource (GET /events, Dashboard UI Phase 11) on top of
// newTestDashboardAPIWithLauncher's parameters - a real *events.Broker,
// not a fake, since Broker.Subscribe already structurally satisfies
// eventSource and a real broker is exactly what tests exercising
// handleEvents need to Publish against.
func newTestDashboardAPIWithEvents(t *testing.T, nodeList *fakeNodeLister, registrar *fakeNodeRegistrar, profileList *fakeProfileLister, profileEditorFake *fakeProfileEditor, instances *fakeInstanceLister, launcher *fakeInstanceLauncher, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister, roster *fakeUserRoster, elevator *fakeUserElevator, settingsSvc *fakeSettingsViewer, metricsSvc *fakeMetricsLister, eventsSrc *events.Broker) *API {
	t.Helper()
	return newTestDashboardAPIWithEngineTransfers(t, nodeList, registrar, profileList, profileEditorFake, instances, launcher, transfers, users, auditLog, roster, elevator, settingsSvc, metricsSvc, eventsSrc, &fakeEngineProvisioner{}, &fakeEngineTransferLister{}, &fakeEngineInventoryLister{})
}

// newTestDashboardAPIWithEngineTransfers is the innermost test
// constructor, adding control over engineProvisioner/engineTransferLister/
// engineInventoryLister (the Engines side: the Engine transfers page and the
// Engine inventory page) on top of newTestDashboardAPIWithEvents'
// parameters - kept separate rather than widening that function's own
// signature, same "existing call sites don't need updating" reasoning as
// newTestDashboardAPIWithRoster's own doc comment. engineInventoryLister is
// folded into this same function rather than given its own further-nested
// constructor - both it and engineTransferLister are the Engines side of the
// same conceptual sidebar group, and nothing currently needs them
// independently controllable.
func newTestDashboardAPIWithEngineTransfers(t *testing.T, nodeList *fakeNodeLister, registrar *fakeNodeRegistrar, profileList *fakeProfileLister, profileEditorFake *fakeProfileEditor, instances *fakeInstanceLister, launcher *fakeInstanceLauncher, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister, roster *fakeUserRoster, elevator *fakeUserElevator, settingsSvc *fakeSettingsViewer, metricsSvc *fakeMetricsLister, eventsSrc *events.Broker, engineProvisionerFake *fakeEngineProvisioner, engineTransfersFake *fakeEngineTransferLister, engineInventoryFake *fakeEngineInventoryLister) *API {
	t.Helper()
	return newTestDashboardAPIWithInventory(t, nodeList, registrar, profileList, profileEditorFake, instances, launcher, transfers, users, auditLog, roster, elevator, settingsSvc, metricsSvc, eventsSrc, engineProvisionerFake, engineTransfersFake, engineInventoryFake, &fakeInventoryLister{})
}

// newTestDashboardAPIWithInventory is the true innermost test constructor,
// adding control over inventoryLister (the Inventory page) on top of
// newTestDashboardAPIWithEngineTransfers' parameters - same "kept
// separate rather than widening an existing signature" reasoning as that
// function's own doc comment.
func newTestDashboardAPIWithInventory(t *testing.T, nodeList *fakeNodeLister, registrar *fakeNodeRegistrar, profileList *fakeProfileLister, profileEditorFake *fakeProfileEditor, instances *fakeInstanceLister, launcher *fakeInstanceLauncher, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister, roster *fakeUserRoster, elevator *fakeUserElevator, settingsSvc *fakeSettingsViewer, metricsSvc *fakeMetricsLister, eventsSrc *events.Broker, engineProvisionerFake *fakeEngineProvisioner, engineTransfersFake *fakeEngineTransferLister, engineInventoryFake *fakeEngineInventoryLister, inventoryFake *fakeInventoryLister) *API {
	t.Helper()
	return newTestDashboardAPIWithCapabilities(t, nodeList, registrar, profileList, profileEditorFake, instances, launcher, transfers, users, auditLog, roster, elevator, &fakeCapabilityGranter{}, settingsSvc, metricsSvc, eventsSrc, engineProvisionerFake, engineTransfersFake, engineInventoryFake, inventoryFake)
}

// newTestDashboardAPIWithCapabilities is the innermost test constructor,
// adding control over capabilityGranter (the Users & permissions page's
// capability grant/revoke form) on top of
// newTestDashboardAPIWithInventory's parameters - same "kept separate"
// reasoning as that function's own doc comment.
func newTestDashboardAPIWithCapabilities(t *testing.T, nodeList *fakeNodeLister, registrar *fakeNodeRegistrar, profileList *fakeProfileLister, profileEditorFake *fakeProfileEditor, instances *fakeInstanceLister, launcher *fakeInstanceLauncher, transfers *fakeTransferLister, users *fakeUserLister, auditLog *fakeAuditLister, roster *fakeUserRoster, elevator *fakeUserElevator, capabilities *fakeCapabilityGranter, settingsSvc *fakeSettingsViewer, metricsSvc *fakeMetricsLister, eventsSrc *events.Broker, engineProvisionerFake *fakeEngineProvisioner, engineTransfersFake *fakeEngineTransferLister, engineInventoryFake *fakeEngineInventoryLister, inventoryFake *fakeInventoryLister) *API {
	t.Helper()
	svc := NewLoginService(&fakeIdentityProvider{}, newFakeUserStore(), testSessionSecret)
	localSvc := NewLocalLoginService(newFakeUserStore(), testSessionSecret)
	breakGlassSvc := NewBreakGlassLoginService(newFakeBreakGlassStore(), testSessionSecret)
	api, err := New(svc, localSvc, breakGlassSvc, newConfiguredFakeBreakGlassStore(), "", testBreakGlassLoginPath, testAuthRateLimitMaxAttempts, testAuthRateLimitWindow, testAuthRecheckInterval, testSessionSecret, nil, nodeList, registrar, profileList, profileEditorFake, instances, launcher, transfers, &fakeTransferInitiator{}, users, auditLog, roster, elevator, capabilities, &fakeLocalAccountManager{}, &fakeSelfAccountManager{}, settingsSvc, &fakeThemeSettingsReader{}, metricsSvc, eventsSrc, engineProvisionerFake, engineTransfersFake, engineInventoryFake, inventoryFake, &fakeSizeEstimator{}, &fakeContainerLogs{}, &fakeAlerts{}, &fakeGroups{}, &fakeSchedule{}, &fakeStale{}, &fakeEmail{}, testLogger())
	if err != nil {
		t.Fatalf("New() error: %v", err)
	}
	return api
}

func TestHandleDashboard_FullPage(t *testing.T) {
	nodes := &fakeNodeLister{nodes: []*db.Node{
		{ID: "node-1", Name: "spark-1", AgentStatus: db.AgentStatusOnline},
		{ID: "node-2", Name: "spark-2", AgentStatus: db.AgentStatusOffline},
	}}
	instances := &fakeInstanceLister{instances: []*db.RunningInstance{
		{ID: "instance-1", PrimaryNodeID: "node-1", Status: db.RunningInstanceStatusRunning},
	}}
	api := newTestDashboardAPI(t, nodes, &fakeProfileLister{}, instances, &fakeTransferLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/dashboard", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<!doctype html>") {
		t.Error("response is not a full HTML document, want a full page load to include the base layout")
	}
	if !strings.Contains(body, "spark-1") {
		t.Error("response does not mention node spark-1 anywhere")
	}
	if !strings.Contains(body, ">2<") {
		t.Errorf("response does not show a node count of 2: %s", body)
	}
}

func TestHandleDashboard_SidebarShowsGroupedNav(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/dashboard", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	for _, want := range []string{
		"<summary>Models</summary>",
		"<summary>Engines</summary>",
		`href="/inventory"`,
		`href="/profiles"`,
		`href="/engine-inventory"`,
		`href="/engine-transfers"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("response does not contain %q: %s", want, body)
		}
	}
	// Models' sidebar group is Inventory + Profiles as of the Models
	// redesign (PLANNING.md Decisions Log) - Transfers is un-navved,
	// reachable only via the Inventory page's own "View transfer history"
	// link, not deleted (GET /transfers still routes).
	if strings.Contains(body, `href="/transfers"`) {
		t.Error("sidebar should no longer link directly to /transfers - Models' group is Inventory + Profiles")
	}
	// The sublinks read "Inventory"/"Profiles"/"Inventory"/"Transfers" - the
	// parent group supplies the context, not the link text.
	if strings.Contains(body, ">Model profiles<") || strings.Contains(body, ">Model transfers<") {
		t.Error("sidebar sublinks should read the short form (Inventory/Profiles), not the old standalone labels")
	}
}

func TestHandleDashboard_HXRequest_ReturnsPartialOnly(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/dashboard", "user-1")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<!doctype html>") || strings.Contains(body, "sidebar") {
		t.Errorf("HX-Request response includes the full page shell, want just the inner content: %s", body)
	}
	if !strings.Contains(body, "Dashboard") {
		t.Error("partial response does not contain the page content")
	}
}

func TestHandleDashboard_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want %q", loc, "/login")
	}
}

func TestHandleDashboard_ListNodesFails(t *testing.T) {
	nodes := &fakeNodeLister{err: errors.New("database unreachable")}
	api := newTestDashboardAPI(t, nodes, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/dashboard", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleNodes_ListsRegisteredNodes(t *testing.T) {
	nodes := &fakeNodeLister{nodes: []*db.Node{
		{ID: "node-1", Name: "spark-1", Hostname: "spark-1.local", RuntimeBackend: db.RuntimeBackendBareMetal, AgentStatus: db.AgentStatusOnline, GPUMemoryGB: 128, CPUMemoryGB: 128},
	}}
	api := newTestDashboardAPI(t, nodes, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/nodes", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "spark-1.local") {
		t.Errorf("response does not mention the node's hostname: %s", body)
	}
	if !strings.Contains(body, "online") {
		t.Errorf("response does not mention the node's agent_status: %s", body)
	}
}

func TestHandleNodes_Empty(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/nodes", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "No nodes registered yet") {
		t.Error("empty-state message missing from response")
	}
}

func TestHandleModelProfiles_ResolvesTargetNodeName(t *testing.T) {
	nodeID := "node-1"
	nodes := &fakeNodeLister{nodes: []*db.Node{{ID: nodeID, Name: "spark-1"}}}
	profiles := &fakeProfileLister{profiles: []*db.Profile{
		{ID: "profile-1", Name: "my-profile", ModelRef: "meta-llama/Llama-3-8B", EngineType: db.ProfileEngineVLLM, TargetNodeID: &nodeID, Port: 8000},
	}}
	api := newTestDashboardAPI(t, nodes, profiles, &fakeInstanceLister{}, &fakeTransferLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "my-profile") || !strings.Contains(body, "meta-llama/Llama-3-8B") {
		t.Errorf("response does not mention the profile's name/model_ref: %s", body)
	}
	if !strings.Contains(body, "spark-1") {
		t.Errorf("response does not resolve target_node_id to the node's name: %s", body)
	}
}

func TestHandleModelProfiles_ListProfilesFails(t *testing.T) {
	profiles := &fakeProfileLister{err: errors.New("database unreachable")}
	api := newTestDashboardAPI(t, &fakeNodeLister{}, profiles, &fakeInstanceLister{}, &fakeTransferLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleModelProfiles_ListInstancesFails(t *testing.T) {
	profiles := &fakeProfileLister{profiles: []*db.Profile{{ID: "profile-1", Name: "my-profile"}}}
	instances := &fakeInstanceLister{err: errors.New("database unreachable")}
	api := newTestDashboardAPI(t, &fakeNodeLister{}, profiles, instances, &fakeTransferLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

// TestHandleModelProfiles_ShowsInstanceStatusAndLoadControl exercises
// Dashboard UI Phase 11's addition to the Model profiles page: a running
// (non-terminal) instance's status is shown, a Developer-tier viewer sees
// the Load control on a profile with no active instance, and a terminal
// (stopped) instance leaves the profile eligible to load again rather
// than showing a stale status.
func TestHandleModelProfiles_ShowsInstanceStatusAndLoadControl(t *testing.T) {
	profiles := &fakeProfileLister{profiles: []*db.Profile{
		{ID: "profile-1", Name: "loaded-profile"},
		{ID: "profile-2", Name: "idle-profile"},
		{ID: "profile-3", Name: "stopped-profile"},
	}}
	instances := &fakeInstanceLister{instances: []*db.RunningInstance{
		{ID: "instance-1", ProfileID: "profile-1", Status: db.RunningInstanceStatusRunning},
		{ID: "instance-3", ProfileID: "profile-3", Status: db.RunningInstanceStatusStopped},
	}}
	users := newFakeUserLister()
	users.byID["dev-1"] = &db.User{ID: "dev-1", Tier: db.TierDeveloper}
	api := newTestDashboardAPIWithAdmin(t, &fakeNodeLister{}, profiles, instances, &fakeTransferLister{}, users, &fakeAuditLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles", "dev-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "status-running") {
		t.Errorf("response does not show the running instance's status: %s", body)
	}
	if !strings.Contains(body, `/instances/instance-1/unload`) {
		t.Errorf("response does not offer Unload for the running instance: %s", body)
	}
	if !strings.Contains(body, `/profiles/profile-2/load`) {
		t.Errorf("response does not offer Load for the idle profile: %s", body)
	}
	if !strings.Contains(body, `/profiles/profile-3/load`) {
		t.Errorf("response does not offer Load for the profile with only a stopped instance: %s", body)
	}
}

// A profile with no active instance shows how its last run ended - the one
// place a failed launch's reason is visible - with a link to the saved log.
func TestHandleModelProfiles_LastRun_ShowsFailureReasonAndLogLink(t *testing.T) {
	stopped := time.Date(2026, 10, 9, 15, 38, 0, 0, time.UTC)
	reason := "instance did not become ready: process exited\n\nCUDA out of memory\nmore log lines"
	profiles := &fakeProfileLister{profiles: []*db.Profile{
		{ID: "profile-1", Name: "failed-profile"},
		{ID: "profile-2", Name: "running-profile"},
		{ID: "profile-3", Name: "never-run"},
		{ID: "profile-4", Name: "stopped-profile"},
	}}
	instances := &fakeInstanceLister{instances: []*db.RunningInstance{
		// newest first, as ListInstances returns them
		{ID: "inst-failed-new", ProfileID: "profile-1", Status: db.RunningInstanceStatusFailed, StoppedAt: &stopped, ErrorMessage: &reason},
		{ID: "inst-stopped-old", ProfileID: "profile-1", Status: db.RunningInstanceStatusStopped},
		{ID: "inst-running", ProfileID: "profile-2", Status: db.RunningInstanceStatusRunning},
		{ID: "inst-failed-before-running", ProfileID: "profile-2", Status: db.RunningInstanceStatusFailed},
		{ID: "inst-stopped", ProfileID: "profile-4", Status: db.RunningInstanceStatusStopped, StoppedAt: &stopped},
	}}
	users := newFakeUserLister()
	users.byID["dev-1"] = &db.User{ID: "dev-1", Tier: db.TierDeveloper}
	api := newTestDashboardAPIWithAdmin(t, &fakeNodeLister{}, profiles, instances, &fakeTransferLister{}, users, &fakeAuditLister{})
	logs := &fakeContainerLogs{latest: map[string]string{"inst-failed-new": "cccccccc-cccc-cccc-cccc-cccccccccccc"}}
	api.containerLogs = logs

	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, newAuthenticatedRequest(t, http.MethodGet, "/profiles", "dev-1"))
	body := rec.Body.String()

	if !strings.Contains(body, "Last run:") || !strings.Contains(body, "status-failed") ||
		!strings.Contains(body, "instance did not become ready: process exited") {
		t.Errorf("failed profile's last run is not shown with its reason: %s", body)
	}
	if strings.Contains(body, "CUDA out of memory") {
		t.Error("only the first line of the failure message belongs on the page")
	}
	if !strings.Contains(body, `href="/logs/cccccccc-cccc-cccc-cccc-cccccccccccc"`) {
		t.Error("the last run does not link to its saved log")
	}
	if n := strings.Count(body, "Last run:"); n != 2 {
		t.Errorf("%d last-run lines, want 2 (failed and stopped profiles only; the running and never-run profiles show none)", n)
	}
	for _, asked := range logs.latestAsked {
		if asked == "inst-running" || asked == "inst-failed-before-running" || asked == "inst-stopped-old" {
			t.Errorf("looked up a log for %s, which is not a last run", asked)
		}
	}
}

func TestHandleModelProfiles_LastRun_NoLogLinkForReadOnly(t *testing.T) {
	profiles := &fakeProfileLister{profiles: []*db.Profile{{ID: "profile-1", Name: "failed-profile"}}}
	msg := "boom"
	instances := &fakeInstanceLister{instances: []*db.RunningInstance{{ID: "inst-1", ProfileID: "profile-1", Status: db.RunningInstanceStatusFailed, ErrorMessage: &msg}}}
	users := newFakeUserLister()
	users.byID["ro-1"] = &db.User{ID: "ro-1", Tier: db.TierReadOnly}
	api := newTestDashboardAPIWithAdmin(t, &fakeNodeLister{}, profiles, instances, &fakeTransferLister{}, users, &fakeAuditLister{})
	api.containerLogs = &fakeContainerLogs{latest: map[string]string{"inst-1": "cccccccc-cccc-cccc-cccc-cccccccccccc"}}

	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, newAuthenticatedRequest(t, http.MethodGet, "/profiles", "ro-1"))
	body := rec.Body.String()
	if !strings.Contains(body, "Last run:") || !strings.Contains(body, "boom") {
		t.Error("a read-only user should still see how the last run ended")
	}
	if strings.Contains(body, "/logs/") {
		t.Error("a read-only user was shown a link to a container log")
	}
}

func TestFirstLine(t *testing.T) {
	for in, want := range map[string]string{
		"":                       "",
		"one line":               "one line",
		"first\nsecond":          "first",
		"  padded  \n\nrest":     "padded",
		strings.Repeat("a", 250): strings.Repeat("a", 200) + "...",
	} {
		if got := firstLine(in, 200); got != want {
			t.Errorf("firstLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHandleModelProfiles_ShowsHealthStatus_OnlyForRunningInstance(t *testing.T) {
	profiles := &fakeProfileLister{profiles: []*db.Profile{
		{ID: "profile-1", Name: "healthy-profile"},
		{ID: "profile-2", Name: "starting-profile"},
	}}
	instances := &fakeInstanceLister{instances: []*db.RunningInstance{
		{ID: "instance-1", ProfileID: "profile-1", Status: db.RunningInstanceStatusRunning, HealthStatus: db.InstanceHealthHealthy},
		// Still starting - hasn't reached the periodic health check yet,
		// so HealthStatus is db.InstanceHealthUnknown at the DB layer, but
		// the row must not surface it as a real verdict.
		{ID: "instance-2", ProfileID: "profile-2", Status: db.RunningInstanceStatusStarting, HealthStatus: db.InstanceHealthUnknown},
	}}
	users := newFakeUserLister()
	users.byID["dev-1"] = &db.User{ID: "dev-1", Tier: db.TierDeveloper}
	api := newTestDashboardAPIWithAdmin(t, &fakeNodeLister{}, profiles, instances, &fakeTransferLister{}, users, &fakeAuditLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles", "dev-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "status-healthy") {
		t.Errorf("response does not show the running instance's healthy status: %s", body)
	}
	if strings.Contains(body, "status-unknown") {
		t.Errorf("response shows a health status for a still-starting instance, want it hidden until running: %s", body)
	}
}

func TestHandleModelProfiles_LoadControlHiddenWithoutCanLaunch(t *testing.T) {
	profiles := &fakeProfileLister{profiles: []*db.Profile{{ID: "profile-1", Name: "my-profile"}}}
	users := newFakeUserLister()
	users.byID["ro-1"] = &db.User{ID: "ro-1", Tier: db.TierReadOnly}
	api := newTestDashboardAPIWithAdmin(t, &fakeNodeLister{}, profiles, &fakeInstanceLister{}, &fakeTransferLister{}, users, &fakeAuditLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles", "ro-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if body := rec.Body.String(); strings.Contains(body, "/profiles/profile-1/load") {
		t.Errorf("Read-only viewer should not be offered Load: %s", body)
	}
}

func TestHandleIndex_RedirectsToDashboard(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if got := rec.Header().Get("Location"); got != "/dashboard" {
		t.Errorf("Location = %q, want %q", got, "/dashboard")
	}
}

func TestStaticAssets_Served(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodGet, "/static/css/main.css", nil)
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "sidebar") {
		t.Error("served CSS does not look like main.css")
	}
}

func TestHandleTransfers_ResolvesDestNodeName(t *testing.T) {
	nodeID := "node-1"
	nodes := &fakeNodeLister{nodes: []*db.Node{{ID: nodeID, Name: "spark-1"}}}
	transfers := &fakeTransferLister{transfers: []*db.ModelTransfer{
		{
			ID: "transfer-1", DestNodeID: nodeID, ModelRef: "meta-llama/Llama-3-8B",
			SourceType: db.TransferSourceInternet, Status: db.TransferStatusTransferring,
			BytesTransferred: 1048576, BytesTotal: 2097152,
		},
	}}
	api := newTestDashboardAPI(t, nodes, &fakeProfileLister{}, &fakeInstanceLister{}, transfers)

	req := newAuthenticatedRequest(t, http.MethodGet, "/transfers", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "meta-llama/Llama-3-8B") {
		t.Errorf("response does not mention the transfer's model_ref: %s", body)
	}
	if !strings.Contains(body, "spark-1") {
		t.Errorf("response does not resolve dest_node_id to the node's name: %s", body)
	}
	if !strings.Contains(body, "transferring") {
		t.Errorf("response does not mention the transfer's status: %s", body)
	}
	if !strings.Contains(body, "1.0 MB / 2.0 MB") {
		t.Errorf("response does not show formatted progress: %s", body)
	}
}

func TestHandleTransfers_Empty(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/transfers", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "No transfers yet") {
		t.Error("empty-state message missing from response")
	}
}

func TestHandleTransfers_ListTransfersFails(t *testing.T) {
	transfers := &fakeTransferLister{err: errors.New("database unreachable")}
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, transfers)

	req := newAuthenticatedRequest(t, http.MethodGet, "/transfers", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleTransfers_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodGet, "/transfers", nil)
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want %q", loc, "/login")
	}
}

func TestHandleAuditLog_AdminAccess_ResolvesActorName(t *testing.T) {
	users := newFakeUserLister()
	users.byID["user-1"] = &db.User{ID: "user-1", DisplayName: "Jane Admin", Tier: db.TierAdmin}
	users.users = []*db.User{
		{ID: "user-1", DisplayName: "Jane Admin", Tier: db.TierAdmin},
		{ID: "user-2", DisplayName: "Sam Developer", Tier: db.TierDeveloper},
	}
	actorID := "user-2"
	auditLog := &fakeAuditLister{records: []*db.AuditRecord{
		{ID: "audit-1", ActorID: &actorID, Action: "elevated_user", ObjectType: "user", ObjectID: "user-3"},
	}}
	api := newTestDashboardAPIWithAdmin(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, users, auditLog)

	req := newAuthenticatedRequest(t, http.MethodGet, "/audit-log", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Sam Developer") {
		t.Errorf("response does not resolve actor_id to the user's display name: %s", body)
	}
	if !strings.Contains(body, "elevated_user") {
		t.Errorf("response does not mention the record's action: %s", body)
	}
}

func TestHandleAuditLog_SuperAdminAction_ShowsSuperAdminLabel(t *testing.T) {
	users := newFakeUserLister()
	users.byID["user-1"] = &db.User{ID: "user-1", DisplayName: "Jane Admin", Tier: db.TierAdmin}
	auditLog := &fakeAuditLister{records: []*db.AuditRecord{
		{ID: "audit-1", IsSuperAdminAction: true, Action: "set_superadmin_password", ObjectType: "break_glass_credential", ObjectID: "n/a"},
	}}
	api := newTestDashboardAPIWithAdmin(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, users, auditLog)

	req := newAuthenticatedRequest(t, http.MethodGet, "/audit-log", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "SuperAdmin") {
		t.Errorf("response does not show the SuperAdmin actor label for an is_superadmin_action record: %s", rec.Body.String())
	}
}

func TestHandleAuditLog_SuperAdminSession_Access(t *testing.T) {
	auditLog := &fakeAuditLister{records: []*db.AuditRecord{{ID: "audit-1", Action: "elevated_user"}}}
	api := newTestDashboardAPIWithAdmin(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), auditLog)

	cookieValue, err := session.Sign(testSessionSecret, session.NewSuperAdmin(sessionDuration))
	if err != nil {
		t.Fatalf("session.Sign() error: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/audit-log", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookieValue})
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d - a SuperAdmin session must not need a FindByID tier lookup to pass", rec.Code, http.StatusOK)
	}
}

func TestHandleAuditLog_NonAdmin_Forbidden(t *testing.T) {
	// The real RBAC decision (which tiers may view the audit log) is
	// internal/audit.Recorder.List's own responsibility, fully covered by
	// that package's tests (TestRecorder_List_NotPermittedBelowAdmin).
	// fakeAuditLister doesn't reimplement that decision - it directly
	// returns rbac.ErrNotPermitted here to test handleAuditLog's own job:
	// translating that error into a 403 response.
	users := newFakeUserLister()
	users.byID["user-1"] = &db.User{ID: "user-1", DisplayName: "Regular Dev", Tier: db.TierDeveloper}
	auditLog := &fakeAuditLister{err: rbac.ErrNotPermitted}
	api := newTestDashboardAPIWithAdmin(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, users, auditLog)

	req := newAuthenticatedRequest(t, http.MethodGet, "/audit-log", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html - a friendly page, not the old raw JSON 403", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Access denied") {
		t.Errorf("body does not contain %q: %s", "Access denied", body)
	}
	if !strings.Contains(body, "developer") {
		t.Errorf("body does not contain the viewer's current tier %q: %s", "developer", body)
	}
}

func TestHandleAuditLog_Empty(t *testing.T) {
	users := newFakeUserLister()
	users.byID["user-1"] = &db.User{ID: "user-1", Tier: db.TierAdmin}
	api := newTestDashboardAPIWithAdmin(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, users, &fakeAuditLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/audit-log", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "No audit records yet") {
		t.Error("empty-state message missing from response")
	}
}

func TestHandleAuditLog_ListFails(t *testing.T) {
	users := newFakeUserLister()
	users.byID["user-1"] = &db.User{ID: "user-1", Tier: db.TierAdmin}
	auditLog := &fakeAuditLister{err: errors.New("database unreachable")}
	api := newTestDashboardAPIWithAdmin(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, users, auditLog)

	req := newAuthenticatedRequest(t, http.MethodGet, "/audit-log", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleAuditLog_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodGet, "/audit-log", nil)
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want %q", loc, "/login")
	}
}

func TestHandleUsers_AdminAccess_ResolvesElevatedByName(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["user-1"] = &db.User{ID: "user-1", DisplayName: "Jane Admin", Tier: db.TierAdmin}
	elevatedBy := "user-1"
	elevatedAt := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	lastLogin := time.Date(2026, 8, 12, 9, 30, 0, 0, time.UTC)
	roster := &fakeUserRoster{users: []*db.User{
		{ID: "user-1", DisplayName: "Jane Admin", Tier: db.TierAdmin},
		{ID: "user-2", DisplayName: "Sam Developer", Tier: db.TierDeveloper, LastLoginAt: &lastLogin, ElevatedBy: &elevatedBy, ElevatedAt: &elevatedAt},
	}}
	api := newTestDashboardAPIWithRoster(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, roster)

	req := newAuthenticatedRequest(t, http.MethodGet, "/users", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Sam Developer") {
		t.Errorf("response does not mention user Sam Developer: %s", body)
	}
	if !strings.Contains(body, "Jane Admin") {
		t.Errorf("response does not resolve elevated_by to the elevator's display name: %s", body)
	}
	if !strings.Contains(body, "developer") {
		t.Errorf("response does not show the developer tier: %s", body)
	}
}

func TestHandleUsers_SuperAdminSession_Access(t *testing.T) {
	roster := &fakeUserRoster{users: []*db.User{{ID: "user-1", DisplayName: "Jane Admin", Tier: db.TierAdmin}}}
	api := newTestDashboardAPIWithRoster(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, roster)

	cookieValue, err := session.Sign(testSessionSecret, session.NewSuperAdmin(sessionDuration))
	if err != nil {
		t.Fatalf("session.Sign() error: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/users", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookieValue})
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d - a SuperAdmin session must not need a FindByID tier lookup to pass", rec.Code, http.StatusOK)
	}
}

func TestHandleUsers_NonAdmin_Forbidden(t *testing.T) {
	// The real RBAC decision (which tiers may view the roster) is
	// rbac.Service.ListUsers's own responsibility, fully covered by that
	// package's tests (TestService_ListUsers_NotPermittedBelowAdmin).
	// fakeUserRoster doesn't reimplement that decision - it directly
	// returns rbac.ErrNotPermitted here to test handleUsers's own job:
	// translating that error into a 403 response.
	viewer := newFakeUserLister()
	viewer.byID["user-1"] = &db.User{ID: "user-1", DisplayName: "Regular Dev", Tier: db.TierDeveloper}
	roster := &fakeUserRoster{err: rbac.ErrNotPermitted}
	api := newTestDashboardAPIWithRoster(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, roster)

	req := newAuthenticatedRequest(t, http.MethodGet, "/users", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html - a friendly page, not the old raw JSON 403", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Access denied") {
		t.Errorf("body does not contain %q: %s", "Access denied", body)
	}
	if !strings.Contains(body, "developer") {
		t.Errorf("body does not contain the viewer's current tier %q: %s", "developer", body)
	}
}

func TestHandleUsers_Empty(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["user-1"] = &db.User{ID: "user-1", Tier: db.TierAdmin}
	api := newTestDashboardAPIWithRoster(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/users", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "No users yet") {
		t.Error("empty-state message missing from response")
	}
}

func TestHandleUsers_ListFails(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["user-1"] = &db.User{ID: "user-1", Tier: db.TierAdmin}
	roster := &fakeUserRoster{err: errors.New("database unreachable")}
	api := newTestDashboardAPIWithRoster(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, roster)

	req := newAuthenticatedRequest(t, http.MethodGet, "/users", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleUsers_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodGet, "/users", nil)
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want %q", loc, "/login")
	}
}

func TestHandleUsers_HXRequest_ReturnsPartialOnly(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["user-1"] = &db.User{ID: "user-1", Tier: db.TierAdmin}
	roster := &fakeUserRoster{users: []*db.User{{ID: "user-1", DisplayName: "Jane Admin", Tier: db.TierAdmin}}}
	api := newTestDashboardAPIWithRoster(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, roster)

	req := newAuthenticatedRequest(t, http.MethodGet, "/users", "user-1")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<!doctype html>") {
		t.Error("HX-Request response includes the full base layout, want partial content only")
	}
	if strings.Contains(body, "sidebar-nav") {
		t.Error("HX-Request response includes the sidebar, want it omitted")
	}
	if !strings.Contains(body, "Jane Admin") {
		t.Errorf("response does not mention the roster's own user: %s", body)
	}
}

func TestHandleUsers_Capabilities_PowerDevRowShowsCheckboxesReflectingGrantState(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	roster := &fakeUserRoster{users: []*db.User{
		{ID: "admin-1", DisplayName: "Jane Admin", Tier: db.TierAdmin},
		{ID: "pd-1", DisplayName: "Sam PowerDev", Tier: db.TierPowerDev},
	}}
	capabilities := &fakeCapabilityGranter{grants: map[string]map[db.Capability]bool{
		"pd-1": {db.CapabilityManageProfileImage: true},
	}}
	api := newTestDashboardAPIWithRosterAndCapabilities(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, roster, capabilities)

	req := newAuthenticatedRequest(t, http.MethodGet, "/users", "admin-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `value="manage_profile_image" checked`) {
		t.Errorf("response does not show manage_profile_image checked for pd-1: %s", body)
	}
	if !strings.Contains(body, `value="manage_model_store"`) || strings.Contains(body, `value="manage_model_store" checked`) {
		t.Errorf("response should offer manage_model_store unchecked for pd-1: %s", body)
	}
	if !strings.Contains(body, "all capabilities (implicit)") {
		t.Errorf("response does not show Jane Admin's capabilities as implicit: %s", body)
	}
}

func TestHandleUsers_Capabilities_ListFailureStillRendersRoster(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	roster := &fakeUserRoster{users: []*db.User{{ID: "pd-1", DisplayName: "Sam PowerDev", Tier: db.TierPowerDev}}}
	capabilities := &fakeCapabilityGranter{listErr: errors.New("database unreachable")}
	api := newTestDashboardAPIWithRosterAndCapabilities(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, roster, capabilities)

	req := newAuthenticatedRequest(t, http.MethodGet, "/users", "admin-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d - a capability grant list failure should not fail the whole page", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "Sam PowerDev") {
		t.Errorf("response does not show the roster despite the capability-list failure: %s", rec.Body.String())
	}
}

func TestHandleSetCapabilityGrant_Success(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	capabilities := &fakeCapabilityGranter{}
	api := newTestDashboardAPIWithRosterAndCapabilities(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, capabilities)

	req := newAuthenticatedFormRequest(t, "/users/pd-1/capabilities", "admin-1", url.Values{"capabilities": {"manage_profile_image"}})
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if loc := rec.Header().Get("HX-Redirect"); loc != "/users" {
		t.Errorf("HX-Redirect = %q, want %q", loc, "/users")
	}
	if len(capabilities.setCalls) != 1 {
		t.Fatalf("SetCapabilityGrants called %d times, want 1", len(capabilities.setCalls))
	}
	call := capabilities.setCalls[0]
	if call.targetUserID != "pd-1" {
		t.Errorf("targetUserID = %q, want %q", call.targetUserID, "pd-1")
	}
	if !call.granted[db.CapabilityManageProfileImage] {
		t.Error("manage_profile_image should be submitted as granted")
	}
	if call.granted[db.CapabilityManageModelStore] {
		t.Error("manage_model_store should be submitted as not granted (its checkbox was absent)")
	}
}

func TestHandleSetCapabilityGrant_Forbidden(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	capabilities := &fakeCapabilityGranter{setErr: rbac.ErrNotPermitted}
	api := newTestDashboardAPIWithRosterAndCapabilities(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, capabilities)

	req := newAuthenticatedFormRequest(t, "/users/target-1/capabilities", "pd-1", url.Values{"capabilities": {"manage_profile_image"}})
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestHandleSetCapabilityGrant_GenericFailure(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	capabilities := &fakeCapabilityGranter{setErr: errors.New("database unreachable")}
	api := newTestDashboardAPIWithRosterAndCapabilities(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, capabilities)

	req := newAuthenticatedFormRequest(t, "/users/target-1/capabilities", "admin-1", url.Values{"capabilities": {"manage_profile_image"}})
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleSetCapabilityGrant_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodPost, "/users/target-1/capabilities", strings.NewReader("capabilities=manage_profile_image"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
}

func TestHandleSettings_AdminAccess_ResolvesUpdatedByName(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["user-1"] = &db.User{ID: "user-1", DisplayName: "Jane Admin", Tier: db.TierAdmin}
	updatedByID := "user-1"
	settingsSvc := &fakeSettingsViewer{
		metricsExport: &db.MetricsExportConfig{BackendType: db.MetricsExportBackendNFS, UpdatedBy: &updatedByID},
		auditSettings: &db.AuditSettings{RetentionMonths: 12, ForwardingProtocol: db.AuditForwardingSyslog},
	}
	api := newTestDashboardAPIWithSettings(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, settingsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/settings", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "nfs") {
		t.Errorf("response does not mention the nfs backend: %s", body)
	}
	if !strings.Contains(body, "Jane Admin") {
		t.Errorf("response does not resolve metrics export updated_by to the user's display name: %s", body)
	}
	if !strings.Contains(body, "12") {
		t.Errorf("response does not mention the retention_months value: %s", body)
	}
	if !strings.Contains(body, "syslog") {
		t.Errorf("response does not mention the forwarding protocol: %s", body)
	}
}

func TestHandleSettings_SuperAdminSession_Access(t *testing.T) {
	settingsSvc := &fakeSettingsViewer{
		metricsExport: &db.MetricsExportConfig{BackendType: db.MetricsExportBackendNone},
		auditSettings: &db.AuditSettings{RetentionMonths: 12},
	}
	api := newTestDashboardAPIWithSettings(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, settingsSvc)

	cookieValue, err := session.Sign(testSessionSecret, session.NewSuperAdmin(sessionDuration))
	if err != nil {
		t.Fatalf("session.Sign() error: %v", err)
	}
	req := httptest.NewRequest(http.MethodGet, "/settings", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookieValue})
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d - a SuperAdmin session must not need a FindByID tier lookup to pass", rec.Code, http.StatusOK)
	}
}

func TestHandleSettings_NonAdmin_Forbidden(t *testing.T) {
	// The real RBAC decision (which tiers may view Settings) is
	// settings.Service.Get's own responsibility, fully covered by that
	// package's tests (TestService_Get_NotPermittedBelowAdmin).
	// fakeSettingsViewer doesn't reimplement that decision - it directly
	// returns rbac.ErrNotPermitted here to test handleSettings's own job:
	// translating that error into a 403 response.
	viewer := newFakeUserLister()
	viewer.byID["user-1"] = &db.User{ID: "user-1", DisplayName: "Regular Dev", Tier: db.TierDeveloper}
	settingsSvc := &fakeSettingsViewer{err: rbac.ErrNotPermitted}
	api := newTestDashboardAPIWithSettings(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, settingsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/settings", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html - a friendly page, not the old raw JSON 403", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "Access denied") {
		t.Errorf("body does not contain %q: %s", "Access denied", body)
	}
	if !strings.Contains(body, "developer") {
		t.Errorf("body does not contain the viewer's current tier %q: %s", "developer", body)
	}
}

func TestHandleSettings_GetFails(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["user-1"] = &db.User{ID: "user-1", Tier: db.TierAdmin}
	settingsSvc := &fakeSettingsViewer{err: errors.New("database unreachable")}
	api := newTestDashboardAPIWithSettings(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, settingsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/settings", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleSettings_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodGet, "/settings", nil)
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want %q", loc, "/login")
	}
}

func TestHandleSettings_NoUpdatesYet_ShowsPlaceholder(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["user-1"] = &db.User{ID: "user-1", Tier: db.TierAdmin}
	settingsSvc := &fakeSettingsViewer{
		metricsExport: &db.MetricsExportConfig{BackendType: db.MetricsExportBackendNone},
		auditSettings: &db.AuditSettings{RetentionMonths: 12, ForwardingProtocol: db.AuditForwardingSyslog},
	}
	api := newTestDashboardAPIWithSettings(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, settingsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/settings", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	if strings.Count(body, "<td>-</td>") < 2 {
		t.Errorf("response does not show the empty-updated-by placeholder for either config row: %s", body)
	}
}

func TestHandleSettings_HXRequest_ReturnsPartialOnly(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["user-1"] = &db.User{ID: "user-1", Tier: db.TierAdmin}
	settingsSvc := &fakeSettingsViewer{
		metricsExport: &db.MetricsExportConfig{BackendType: db.MetricsExportBackendS3},
		auditSettings: &db.AuditSettings{RetentionMonths: 12, ForwardingProtocol: db.AuditForwardingGELF},
	}
	api := newTestDashboardAPIWithSettings(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, settingsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/settings", "user-1")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<!doctype html>") {
		t.Error("HX-Request response includes the full base layout, want partial content only")
	}
	if strings.Contains(body, "sidebar-nav") {
		t.Error("HX-Request response includes the sidebar, want it omitted")
	}
	if !strings.Contains(body, "s3") {
		t.Errorf("response does not mention the s3 backend: %s", body)
	}
}

func TestHandleMetrics_FullPage_ShowsNodeSummaryAndChartData(t *testing.T) {
	nodes := &fakeNodeLister{nodes: []*db.Node{{ID: "node-1", Name: "spark-1"}}}
	profiles := &fakeProfileLister{profiles: []*db.Profile{{ID: "profile-1", Name: "llama-70b"}}}
	port := 8000
	instances := &fakeInstanceLister{instances: []*db.RunningInstance{{
		ID: "instance-1", ProfileID: "profile-1", PrimaryNodeID: "node-1",
		Status: db.RunningInstanceStatusRunning, ActualPort: &port,
	}}}
	recordedAt := time.Date(2026, 8, 12, 10, 30, 0, 0, time.UTC)
	metricsSvc := &fakeMetricsLister{
		latestByNode: []*db.Metric{{
			NodeID: "node-1", RecordedAt: recordedAt,
			CPUUtilizationPct: 10, SystemMemoryUsedMB: 4096, SystemMemoryTotalMB: 16384,
		}},
		recent: []*db.Metric{{NodeID: "node-1", RecordedAt: recordedAt, CPUUtilizationPct: 10}},
		latestGPUByNode: []*db.GPUMetric{{
			NodeID: "node-1", GPUIndex: 0, RecordedAt: recordedAt,
			UtilizationPct: 42.5, MemoryUsedMB: 8192, MemoryTotalMB: 24576,
		}},
		recentGPU: []*db.GPUMetric{{NodeID: "node-1", GPUIndex: 0, RecordedAt: recordedAt, UtilizationPct: 42.5}},
	}
	api := newTestDashboardAPIWithMetrics(t, nodes, profiles, instances, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, metricsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/metrics", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "spark-1") {
		t.Errorf("response does not resolve node_id to the node's name: %s", body)
	}
	if !strings.Contains(body, "42.5%") {
		t.Errorf("response does not show the GPU utilization percentage: %s", body)
	}
	if !strings.Contains(body, "llama-70b") || !strings.Contains(body, "8000") {
		t.Errorf("response does not show the running model name and port: %s", body)
	}
	if !strings.Contains(body, `"label":"spark-1 GPU 0"`) {
		t.Errorf("response does not embed the GPU chart series JSON with the resolved node/GPU label: %s", body)
	}
}

func TestHandleMetrics_Empty(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/metrics", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "No telemetry reported yet") {
		t.Error("empty-state message missing from response")
	}
}

func TestHandleMetrics_ListLatestByNodeFails(t *testing.T) {
	metricsSvc := &fakeMetricsLister{latestByNodeErr: errors.New("database unreachable")}
	api := newTestDashboardAPIWithMetrics(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, metricsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/metrics", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleMetrics_ListRecentFails(t *testing.T) {
	metricsSvc := &fakeMetricsLister{recentErr: errors.New("database unreachable")}
	api := newTestDashboardAPIWithMetrics(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, metricsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/metrics", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleMetrics_ListLatestGPUByNodeFails(t *testing.T) {
	metricsSvc := &fakeMetricsLister{latestGPUByNodeErr: errors.New("database unreachable")}
	api := newTestDashboardAPIWithMetrics(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, metricsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/metrics", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleMetrics_ListRecentGPUFails(t *testing.T) {
	metricsSvc := &fakeMetricsLister{recentGPUErr: errors.New("database unreachable")}
	api := newTestDashboardAPIWithMetrics(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, metricsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/metrics", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleMetricsChartData_ReturnsJSON(t *testing.T) {
	nodes := &fakeNodeLister{nodes: []*db.Node{{ID: "node-1", Name: "spark-1"}}}
	recordedAt := time.Now()
	metricsSvc := &fakeMetricsLister{
		recent:    []*db.Metric{{NodeID: "node-1", RecordedAt: recordedAt, CPUUtilizationPct: 10}},
		recentGPU: []*db.GPUMetric{{NodeID: "node-1", GPUIndex: 0, RecordedAt: recordedAt, UtilizationPct: 42.5}},
	}
	api := newTestDashboardAPIWithMetrics(t, nodes, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, metricsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/metrics/chart-data", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want %q", ct, "application/json")
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("Unmarshal() error: %v", err)
	}
	for _, key := range []string{"gpuUtilization", "gpuMemory", "cpu", "systemMemory"} {
		if _, ok := got[key]; !ok {
			t.Errorf("response missing key %q: %s", key, rec.Body.String())
		}
	}
}

func TestHandleMetricsChartData_ListRecentFails(t *testing.T) {
	metricsSvc := &fakeMetricsLister{recentErr: errors.New("database unreachable")}
	api := newTestDashboardAPIWithMetrics(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, metricsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/metrics/chart-data", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleMetrics_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want %q", loc, "/login")
	}
}

func TestHandleMetrics_HXRequest_ReturnsPartialOnly(t *testing.T) {
	nodes := &fakeNodeLister{nodes: []*db.Node{{ID: "node-1", Name: "spark-1"}}}
	metricsSvc := &fakeMetricsLister{
		latestByNode:    []*db.Metric{{NodeID: "node-1", RecordedAt: time.Now()}},
		latestGPUByNode: []*db.GPUMetric{{NodeID: "node-1", GPUIndex: 0, RecordedAt: time.Now()}},
	}
	api := newTestDashboardAPIWithMetrics(t, nodes, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, metricsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/metrics", "user-1")
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	body := rec.Body.String()
	if strings.Contains(body, "<!doctype html>") {
		t.Error("HX-Request response includes the full base layout, want partial content only")
	}
	if strings.Contains(body, "sidebar-nav") {
		t.Error("HX-Request response includes the sidebar, want it omitted")
	}
	if !strings.Contains(body, "spark-1") {
		t.Errorf("response does not mention the node's name: %s", body)
	}
}

func TestReachableTiers(t *testing.T) {
	tests := []struct {
		name  string
		actor rbac.Actor
		from  db.Tier
		want  []string
	}{
		{"admin from read_only", rbac.Actor{Tier: db.TierAdmin}, db.TierReadOnly, []string{"developer"}},
		{"admin from developer", rbac.Actor{Tier: db.TierAdmin}, db.TierDeveloper, []string{"read_only", "power_dev"}},
		{"admin from power_dev", rbac.Actor{Tier: db.TierAdmin}, db.TierPowerDev, []string{"developer"}},
		{"admin from admin - no authority over another Admin", rbac.Actor{Tier: db.TierAdmin}, db.TierAdmin, nil},
		{"developer actor has no elevation authority at all", rbac.Actor{Tier: db.TierDeveloper}, db.TierReadOnly, nil},
		{"superadmin from developer - every other tier reachable", rbac.Actor{IsSuperAdmin: true}, db.TierDeveloper, []string{"read_only", "power_dev", "admin"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := reachableTiers(tt.actor, tt.from)
			if len(got) != len(tt.want) {
				t.Fatalf("reachableTiers() = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("reachableTiers()[%d] = %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestIsKnownTier(t *testing.T) {
	for _, tier := range allTiers {
		if !isKnownTier(tier) {
			t.Errorf("isKnownTier(%q) = false, want true", tier)
		}
	}
	if isKnownTier(db.Tier("not_a_real_tier")) {
		t.Error("isKnownTier(\"not_a_real_tier\") = true, want false")
	}
}

// newAuthenticatedFormRequest builds a POST request with a
// form-urlencoded body and a valid session cookie for userID - the
// tier-change form's own submission shape (a real <form>, not JSON).
func newAuthenticatedFormRequest(t *testing.T, target, userID string, form url.Values) *http.Request {
	t.Helper()
	cookieValue, err := session.Sign(testSessionSecret, session.New(userID, sessionDuration))
	if err != nil {
		t.Fatalf("session.Sign() error: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookieValue})
	addValidCSRF(req)
	return req
}

func TestHandleElevateUser_Success(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	elevator := &fakeUserElevator{}
	api := newTestDashboardAPIWithElevator(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, elevator, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/users/target-1/tier", "admin-1", url.Values{"tier": {"developer"}})
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusNoContent, rec.Body.String())
	}
	if got := rec.Header().Get("HX-Redirect"); got != "/users" {
		t.Errorf("HX-Redirect header = %q, want %q", got, "/users")
	}
	if len(elevator.calls) != 1 {
		t.Fatalf("ElevateTier called %d times, want 1", len(elevator.calls))
	}
	call := elevator.calls[0]
	if call.targetUserID != "target-1" || call.toTier != db.TierDeveloper {
		t.Errorf("ElevateTier call = %+v, want targetUserID=target-1 toTier=developer", call)
	}
	if call.actor.UserID != "admin-1" || call.actor.Tier != db.TierAdmin {
		t.Errorf("ElevateTier actor = %+v, want the resolved viewer's own actor", call.actor)
	}
}

func TestHandleElevateUser_Forbidden(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["dev-1"] = &db.User{ID: "dev-1", Tier: db.TierDeveloper}
	elevator := &fakeUserElevator{err: rbac.ErrNotPermitted}
	api := newTestDashboardAPIWithElevator(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, elevator, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/users/target-1/tier", "dev-1", url.Values{"tier": {"power_dev"}})
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestHandleElevateUser_UserNotFound(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	elevator := &fakeUserElevator{err: db.ErrUserNotFound}
	api := newTestDashboardAPIWithElevator(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, elevator, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/users/does-not-exist/tier", "admin-1", url.Values{"tier": {"developer"}})
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestHandleElevateUser_InvalidTier(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	elevator := &fakeUserElevator{}
	api := newTestDashboardAPIWithElevator(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, elevator, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/users/target-1/tier", "admin-1", url.Values{"tier": {"super_ultra_admin"}})
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if len(elevator.calls) != 0 {
		t.Error("ElevateTier was called despite an invalid tier value - input must be validated before the Service call")
	}
}

func TestHandleElevateUser_MissingTier(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	elevator := &fakeUserElevator{}
	api := newTestDashboardAPIWithElevator(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, elevator, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/users/target-1/tier", "admin-1", url.Values{})
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}

func TestHandleElevateUser_GenericFailure(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	elevator := &fakeUserElevator{err: errors.New("database unreachable")}
	api := newTestDashboardAPIWithElevator(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, elevator, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/users/target-1/tier", "admin-1", url.Values{"tier": {"developer"}})
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleElevateUser_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodPost, "/users/target-1/tier", strings.NewReader(url.Values{"tier": {"developer"}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want %q", loc, "/login")
	}
}

func TestHandleNodes_CanRegister_ShownForAdmin(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	api := newTestDashboardAPIWithRegistrar(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/nodes", "admin-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "/nodes/register") {
		t.Errorf("response does not show a Register node link for an Admin viewer: %s", rec.Body.String())
	}
}

func TestHandleNodes_CanRegister_HiddenForDeveloper(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["dev-1"] = &db.User{ID: "dev-1", Tier: db.TierDeveloper}
	api := newTestDashboardAPIWithRegistrar(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/nodes", "dev-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if strings.Contains(rec.Body.String(), "/nodes/register") {
		t.Error("response shows a Register node link for a Developer viewer, want it hidden")
	}
}

func TestHandleRegisterNodeForm_AdminAccess(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	api := newTestDashboardAPIWithRegistrar(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/nodes/register", "admin-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), `name="gpu_memory_gb"`) {
		t.Errorf("response does not show the registration form: %s", rec.Body.String())
	}
}

func TestHandleRegisterNodeForm_Forbidden(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["dev-1"] = &db.User{ID: "dev-1", Tier: db.TierDeveloper}
	api := newTestDashboardAPIWithRegistrar(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/nodes/register", "dev-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestHandleRegisterNodeForm_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodGet, "/nodes/register", nil)
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want %q", loc, "/login")
	}
}

func registerNodeForm(overrides url.Values) url.Values {
	form := url.Values{
		"name":            {"spark-1"},
		"hostname":        {"spark-1.internal"},
		"ip_address":      {"10.0.0.11"},
		"runtime_backend": {"bare-metal"},
		"gpu_memory_gb":   {"128"},
		"cpu_memory_gb":   {"128"},
	}
	for k, v := range overrides {
		form[k] = v
	}
	return form
}

func TestHandleRegisterNode_Success(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	registrar := &fakeNodeRegistrar{node: &db.Node{Name: "spark-1"}, bearerToken: "plaintext-token-shown-once"}
	api := newTestDashboardAPIWithRegistrar(t, &fakeNodeLister{}, registrar, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/nodes/register", "admin-1", registerNodeForm(nil))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, "plaintext-token-shown-once") {
		t.Errorf("response does not show the bearer token: %s", body)
	}
	if len(registrar.calls) != 1 {
		t.Fatalf("RegisterNode called %d times, want 1", len(registrar.calls))
	}
	params := registrar.calls[0].params
	if params.Name != "spark-1" || params.Hostname != "spark-1.internal" || params.RuntimeBackend != db.RuntimeBackendBareMetal {
		t.Errorf("RegisterNode params = %+v, want the submitted form values", params)
	}
	if params.GPUMemoryGB != 128 || params.CPUMemoryGB != 128 {
		t.Errorf("RegisterNode params memory = %v/%v, want 128/128", params.GPUMemoryGB, params.CPUMemoryGB)
	}
}

func TestHandleRegisterNode_DockerGPURuntimeBackend(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	registrar := &fakeNodeRegistrar{node: &db.Node{Name: "workstation-1"}, bearerToken: "token"}
	api := newTestDashboardAPIWithRegistrar(t, &fakeNodeLister{}, registrar, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	form := registerNodeForm(url.Values{"runtime_backend": {"podman"}})
	req := newAuthenticatedFormRequest(t, "/nodes/register", "admin-1", form)
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(registrar.calls) != 1 {
		t.Fatalf("RegisterNode called %d times, want 1", len(registrar.calls))
	}
	params := registrar.calls[0].params
	if params.RuntimeBackend != db.RuntimeBackendPodman {
		t.Errorf("RuntimeBackend = %v, want podman", params.RuntimeBackend)
	}
}

func TestHandleRegisterNode_IsUnifiedMemory(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	registrar := &fakeNodeRegistrar{node: &db.Node{Name: "spark-1"}, bearerToken: "token"}
	api := newTestDashboardAPIWithRegistrar(t, &fakeNodeLister{}, registrar, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	// An unchecked checkbox submits nothing at all - the handler must
	// treat its absence as false, not fail to parse.
	req := newAuthenticatedFormRequest(t, "/nodes/register", "admin-1", registerNodeForm(nil))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if registrar.calls[0].params.IsUnifiedMemory {
		t.Error("IsUnifiedMemory = true, want false when the checkbox is unchecked")
	}

	form := registerNodeForm(url.Values{"is_unified_memory": {"on"}})
	req = newAuthenticatedFormRequest(t, "/nodes/register", "admin-1", form)
	rec = httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if len(registrar.calls) != 2 || !registrar.calls[1].params.IsUnifiedMemory {
		t.Error("IsUnifiedMemory = false, want true when the checkbox is checked")
	}
}

func TestHandleRegisterNode_Forbidden(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["dev-1"] = &db.User{ID: "dev-1", Tier: db.TierDeveloper}
	registrar := &fakeNodeRegistrar{err: rbac.ErrNotPermitted}
	api := newTestDashboardAPIWithRegistrar(t, &fakeNodeLister{}, registrar, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/nodes/register", "dev-1", registerNodeForm(nil))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestHandleRegisterNode_InvalidNode_RedisplaysFormWithError(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	registrar := &fakeNodeRegistrar{err: nodes.ErrInvalidNode}
	api := newTestDashboardAPIWithRegistrar(t, &fakeNodeLister{}, registrar, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/nodes/register", "admin-1", registerNodeForm(nil))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "spark-1") {
		t.Errorf("response does not preserve the submitted name value: %s", body)
	}
	if !strings.Contains(body, "form-error") {
		t.Errorf("response does not show the error message: %s", body)
	}
}

func TestHandleRegisterNode_NonNumericMemory_BadRequest(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["admin-1"] = &db.User{ID: "admin-1", Tier: db.TierAdmin}
	registrar := &fakeNodeRegistrar{}
	api := newTestDashboardAPIWithRegistrar(t, &fakeNodeLister{}, registrar, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/nodes/register", "admin-1", registerNodeForm(url.Values{"gpu_memory_gb": {"not-a-number"}}))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if len(registrar.calls) != 0 {
		t.Error("RegisterNode was called despite a non-numeric gpu_memory_gb - input must be validated before the Service call")
	}
}

func TestHandleRegisterNode_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodPost, "/nodes/register", strings.NewReader(registerNodeForm(nil).Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want %q", loc, "/login")
	}
}

func TestHandleModelProfiles_CanManage_ShownForPowerDev(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, &fakeProfileEditor{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles", "pd-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "/profiles/new") {
		t.Errorf("response does not show a New profile link for a PowerDev viewer: %s", rec.Body.String())
	}
}

func TestHandleModelProfiles_CanManage_HiddenForDeveloper(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["dev-1"] = &db.User{ID: "dev-1", Tier: db.TierDeveloper}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, &fakeProfileEditor{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles", "dev-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if strings.Contains(rec.Body.String(), "/profiles/new") {
		t.Error("response shows a New profile link for a Developer viewer, want it hidden")
	}
}

func TestHandleNewProfileForm_PowerDevAccess(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, &fakeProfileEditor{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles/new", "pd-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), `id="inventory-options"`) {
		t.Errorf("response does not show the profile form: %s", rec.Body.String())
	}
	// The name field says what the name is for and what it may contain.
	for _, want := range []string{`maxlength="64"`, "model id clients use", "no spaces or commas", "Qwen3-Coder-Next-NVFP4-GB10-vllm-tp2-ctx32k"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("profile form is missing the name guidance %q", want)
		}
	}
}

func TestHandleNewProfileForm_Forbidden(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["dev-1"] = &db.User{ID: "dev-1", Tier: db.TierDeveloper}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, &fakeProfileEditor{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles/new", "dev-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestHandleNewProfileForm_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodGet, "/profiles/new", nil)
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want %q", loc, "/login")
	}
}

func TestHandleEditProfileForm_PrefillsExistingValues(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	nodeID := "node-1"
	memGB := 40.0
	quant := "Q4_K_M"
	image := "nvcr.io/nvidia/vllm:26.06-py3"
	profileEditorFake := &fakeProfileEditor{getResult: &db.Profile{
		ID: "profile-1", Name: "llama-70b", ModelRef: "meta-llama/Llama-3-70B", EngineType: db.ProfileEngineVLLM,
		EngineParams: []byte(`{"tensor_parallel_size":2}`), RequiredMemoryGB: &memGB, Quantization: quant, Format: db.ModelFormatGGUF, Image: &image, TargetNodeID: &nodeID, Port: 8001,
	}}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, profileEditorFake, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles/profile-1/edit", "pd-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	// The model_ref/quantization/format triple is no longer a plain text
	// field - it round-trips through the hidden prefill-entry input as an
	// encodeEntry-encoded value (internal/httpapi/inventory_transfer.go),
	// which percent-encodes "/" - so this checks the slash-free remainder
	// of the model ref, not the literal "meta-llama/Llama-3-70B" string.
	if !strings.Contains(body, "llama-70b") || !strings.Contains(body, "Llama-3-70B") {
		t.Errorf("response does not preserve the existing name/model_ref: %s", body)
	}
	if !strings.Contains(body, `tensor_parallel_size`) {
		t.Errorf("response does not preserve the existing engine_params: %s", body)
	}
	if !strings.Contains(body, "nvcr.io/nvidia/vllm:26.06-py3") {
		t.Errorf("response does not preserve the existing image override: %s", body)
	}
	if !strings.Contains(body, "Q4_K_M") {
		t.Errorf("response does not preserve the existing quantization: %s", body)
	}
	if !strings.Contains(body, "action=\"/profiles/profile-1/edit\"") {
		t.Errorf("response does not post back to the edit URL: %s", body)
	}
}

func TestHandleEditProfileForm_NotFound(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	profileEditorFake := &fakeProfileEditor{getErr: db.ErrProfileNotFound}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, profileEditorFake, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles/does-not-exist/edit", "pd-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestHandleEditProfileForm_Forbidden(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["dev-1"] = &db.User{ID: "dev-1", Tier: db.TierDeveloper}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, &fakeProfileEditor{}, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/profiles/profile-1/edit", "dev-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func profileForm(overrides url.Values) url.Values {
	form := url.Values{
		"name":           {"llama-70b"},
		"entry":          {encodeEntry("meta-llama/Llama-3-70B", "", db.ModelFormatSafetensors)},
		"engine_type":    {"vllm"},
		"target_node_id": {"node-1"},
		"port":           {"8001"},
	}
	for k, v := range overrides {
		form[k] = v
	}
	return form
}

func TestHandleCreateProfile_Success(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	profileEditorFake := &fakeProfileEditor{}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, profileEditorFake, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/profiles/new", "pd-1", profileForm(nil))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusSeeOther, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != "/profiles" {
		t.Errorf("Location header = %q, want %q", got, "/profiles")
	}
	if len(profileEditorFake.created) != 1 {
		t.Fatalf("CreateProfile called %d times, want 1", len(profileEditorFake.created))
	}
	params := profileEditorFake.created[0]
	if params.Name != "llama-70b" || params.ModelRef != "meta-llama/Llama-3-70B" || params.EngineType != db.ProfileEngineVLLM {
		t.Errorf("CreateProfile params = %+v, want the submitted form values", params)
	}
	if params.Port != 8001 || params.TargetNodeID != "node-1" {
		t.Errorf("CreateProfile params port/target = %v/%v, want 8001/node-1", params.Port, params.TargetNodeID)
	}
	if string(params.EngineParams) != "{}" {
		t.Errorf("CreateProfile params.EngineParams = %s, want {} for a blank submission", params.EngineParams)
	}
}

func TestHandleCreateProfile_Quantization(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	profileEditorFake := &fakeProfileEditor{}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, profileEditorFake, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/profiles/new", "pd-1", profileForm(url.Values{
		"engine_type": {"llamacpp"},
		"entry":       {encodeEntry("meta-llama/Llama-3-70B", "Q4_K_M", db.ModelFormatGGUF)},
	}))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusSeeOther, rec.Body.String())
	}
	if len(profileEditorFake.created) != 1 {
		t.Fatalf("CreateProfile called %d times, want 1", len(profileEditorFake.created))
	}
	params := profileEditorFake.created[0]
	if params.Quantization != "Q4_K_M" {
		t.Errorf("CreateProfile params.Quantization = %q, want %q", params.Quantization, "Q4_K_M")
	}
	if params.Format != db.ModelFormatGGUF {
		t.Errorf("CreateProfile params.Format = %q, want %q", params.Format, db.ModelFormatGGUF)
	}
}

func TestHandleCreateProfile_Image(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	profileEditorFake := &fakeProfileEditor{}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, profileEditorFake, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/profiles/new", "pd-1", profileForm(url.Values{"image": {"nvcr.io/nvidia/vllm:26.06-py3"}}))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusSeeOther, rec.Body.String())
	}
	if len(profileEditorFake.created) != 1 {
		t.Fatalf("CreateProfile called %d times, want 1", len(profileEditorFake.created))
	}
	params := profileEditorFake.created[0]
	if params.Image == nil || *params.Image != "nvcr.io/nvidia/vllm:26.06-py3" {
		t.Errorf("CreateProfile params.Image = %v, want %q", params.Image, "nvcr.io/nvidia/vllm:26.06-py3")
	}
}

func TestHandleCreateProfile_Forbidden(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["dev-1"] = &db.User{ID: "dev-1", Tier: db.TierDeveloper}
	profileEditorFake := &fakeProfileEditor{createErr: rbac.ErrNotPermitted}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, profileEditorFake, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/profiles/new", "dev-1", profileForm(nil))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestHandleCreateProfile_InvalidProfile_RedisplaysFormWithError(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	profileEditorFake := &fakeProfileEditor{createErr: profiles.ErrInvalidProfile}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, profileEditorFake, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/profiles/new", "pd-1", profileForm(nil))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "llama-70b") {
		t.Errorf("response does not preserve the submitted name value: %s", body)
	}
	if !strings.Contains(body, "form-error") {
		t.Errorf("response does not show the error message: %s", body)
	}
}

func TestHandleCreateProfile_InvalidName_RedisplaysFormWithTheReason(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	reason := fmt.Errorf("%w: name %q contains whitespace", profiles.ErrInvalidProfile, "my model")
	profileEditorFake := &fakeProfileEditor{createErr: reason}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, profileEditorFake, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/profiles/new", "pd-1", profileForm(nil))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if !strings.Contains(rec.Body.String(), "contains whitespace") {
		t.Errorf("response does not show why the name was refused: %s", rec.Body.String())
	}
}

func TestHandleCreateProfile_NonNumericPort_BadRequest(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	profileEditorFake := &fakeProfileEditor{}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, profileEditorFake, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/profiles/new", "pd-1", profileForm(url.Values{"port": {"not-a-number"}}))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
	if len(profileEditorFake.created) != 0 {
		t.Error("CreateProfile was called despite a non-numeric port - input must be validated before the Service call")
	}
}

func TestHandleCreateProfile_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPI(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{})

	req := httptest.NewRequest(http.MethodPost, "/profiles/new", strings.NewReader(profileForm(nil).Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if loc := rec.Header().Get("Location"); loc != "/login" {
		t.Errorf("Location = %q, want %q", loc, "/login")
	}
}

func TestHandleUpdateProfile_Success(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	profileEditorFake := &fakeProfileEditor{}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, profileEditorFake, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/profiles/profile-1/edit", "pd-1", profileForm(nil))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusSeeOther, rec.Body.String())
	}
	if len(profileEditorFake.updated) != 1 {
		t.Fatalf("UpdateProfile called %d times, want 1", len(profileEditorFake.updated))
	}
	if profileEditorFake.updated[0].ID != "profile-1" {
		t.Errorf("UpdateProfile params.ID = %q, want %q", profileEditorFake.updated[0].ID, "profile-1")
	}
}

func TestHandleUpdateProfile_NotFound(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["pd-1"] = &db.User{ID: "pd-1", Tier: db.TierPowerDev}
	profileEditorFake := &fakeProfileEditor{updateErr: db.ErrProfileNotFound}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, profileEditorFake, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/profiles/does-not-exist/edit", "pd-1", profileForm(nil))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusNotFound)
	}
}

func TestHandleUpdateProfile_Forbidden(t *testing.T) {
	viewer := newFakeUserLister()
	viewer.byID["dev-1"] = &db.User{ID: "dev-1", Tier: db.TierDeveloper}
	profileEditorFake := &fakeProfileEditor{updateErr: rbac.ErrNotPermitted}
	api := newTestDashboardAPIWithProfileEditor(t, &fakeNodeLister{}, &fakeNodeRegistrar{}, &fakeProfileLister{}, profileEditorFake, &fakeInstanceLister{}, &fakeTransferLister{}, viewer, &fakeAuditLister{}, &fakeUserRoster{}, &fakeUserElevator{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedFormRequest(t, "/profiles/profile-1/edit", "dev-1", profileForm(nil))
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
	}
}

func TestHumanizeUptime(t *testing.T) {
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{
		{-5 * time.Second, "0s"},
		{0, "0s"},
		{42 * time.Second, "42s"},
		{59 * time.Second, "59s"},
		{90 * time.Second, "1m"},
		{59 * time.Minute, "59m"},
		{time.Hour + 47*time.Minute, "1h 47m"},
		{25*time.Hour + 3*time.Minute, "25h 3m"},
	} {
		if got := humanizeUptime(tc.d); got != tc.want {
			t.Errorf("humanizeUptime(%s) = %q, want %q", tc.d, got, tc.want)
		}
	}
}

func TestBuildDashboardLiveData_GroupsByInstanceAndTrims(t *testing.T) {
	inst1 := "inst-1"
	inst2 := "inst-2"
	base := time.Date(2026, 9, 10, 15, 0, 0, 0, time.UTC)

	var gpu []*db.GPUMetric
	// 30 readings for inst-1 (more than dashboardLoadBars=24), 3 for inst-2.
	for i := 0; i < 30; i++ {
		gpu = append(gpu, &db.GPUMetric{
			RecordedAt: base.Add(time.Duration(i) * 5 * time.Second), NodeID: "node-1", GPUIndex: 0,
			RunningInstanceID: &inst1, UtilizationPct: float64(i), MemoryUsedMB: 500, MemoryTotalMB: 1000,
		})
	}
	for i := 0; i < 3; i++ {
		gpu = append(gpu, &db.GPUMetric{
			RecordedAt: base.Add(time.Duration(i) * 5 * time.Second), NodeID: "node-2", GPUIndex: 0,
			RunningInstanceID: &inst2, UtilizationPct: 10, MemoryUsedMB: 250, MemoryTotalMB: 1000,
		})
	}
	// A reading with no correlated instance must be ignored, not crash.
	gpu = append(gpu, &db.GPUMetric{RecordedAt: base, NodeID: "node-3", GPUIndex: 0, RunningInstanceID: nil, UtilizationPct: 99})

	instances := []*db.RunningInstance{
		{ID: inst1, Status: db.RunningInstanceStatusRunning, StartedAt: base, HealthStatus: db.InstanceHealthHealthy},
		{ID: inst2, Status: db.RunningInstanceStatusStarting, StartedAt: base},
		{ID: "inst-stopped", Status: db.RunningInstanceStatusStopped, StartedAt: base},
	}

	got := buildDashboardLiveData(instances, gpu)

	if len(got.Instances) != 2 {
		t.Fatalf("got %d instance entries, want 2 (stopped one excluded): %+v", len(got.Instances), got.Instances)
	}
	byID := map[string]dashboardInstanceLoad{}
	for _, l := range got.Instances {
		byID[l.ID] = l
	}
	one, ok := byID[inst1]
	if !ok {
		t.Fatalf("inst-1 missing from result")
	}
	if len(one.GPUUtil) != dashboardLoadBars {
		t.Errorf("inst-1 GPUUtil len = %d, want %d (trimmed to newest)", len(one.GPUUtil), dashboardLoadBars)
	}
	// Newest reading is i=29 (util 29); trimming keeps the last 24, so the
	// final entry must be 29, not 23.
	if last := one.GPUUtil[len(one.GPUUtil)-1]; last != 29 {
		t.Errorf("inst-1 newest GPUUtil = %v, want 29 (kept the newest, not the oldest)", last)
	}
	if one.GPUMem[0] != 50 {
		t.Errorf("inst-1 GPUMem[0] = %v, want 50 (500/1000*100)", one.GPUMem[0])
	}
	two := byID[inst2]
	if len(two.GPUUtil) != 3 {
		t.Errorf("inst-2 GPUUtil len = %d, want 3 (fewer than the cap, no padding)", len(two.GPUUtil))
	}
	if two.Status != "starting" {
		t.Errorf("inst-2 status = %q, want starting", two.Status)
	}
}

func TestBuildDashboardLiveData_AveragesMultipleGPUsPerReading(t *testing.T) {
	inst := "inst-1"
	ts := time.Date(2026, 9, 10, 15, 0, 0, 0, time.UTC)
	gpu := []*db.GPUMetric{
		{RecordedAt: ts, NodeID: "n", GPUIndex: 0, RunningInstanceID: &inst, UtilizationPct: 20, MemoryUsedMB: 100, MemoryTotalMB: 1000},
		{RecordedAt: ts, NodeID: "n", GPUIndex: 1, RunningInstanceID: &inst, UtilizationPct: 80, MemoryUsedMB: 300, MemoryTotalMB: 1000},
	}
	instances := []*db.RunningInstance{{ID: inst, Status: db.RunningInstanceStatusRunning, StartedAt: ts}}

	got := buildDashboardLiveData(instances, gpu)
	if len(got.Instances) != 1 || len(got.Instances[0].GPUUtil) != 1 {
		t.Fatalf("unexpected shape: %+v", got.Instances)
	}
	if got.Instances[0].GPUUtil[0] != 50 {
		t.Errorf("averaged GPUUtil = %v, want 50 ((20+80)/2)", got.Instances[0].GPUUtil[0])
	}
	if got.Instances[0].GPUMem[0] != 20 {
		t.Errorf("averaged GPUMem = %v, want 20 ((10%%+30%%)/2)", got.Instances[0].GPUMem[0])
	}
}

func TestHandleDashboard_ShowsRunningInstanceDetail(t *testing.T) {
	nodes := &fakeNodeLister{nodes: []*db.Node{{ID: "node-1", Name: "spark-1", AgentStatus: db.AgentStatusOnline}}}
	profiles := &fakeProfileLister{profiles: []*db.Profile{
		{ID: "profile-1", Name: "qwen-test", ModelRef: "Qwen/Qwen2.5-0.5B-Instruct", EngineType: db.ProfileEngineVLLM},
	}}
	instances := &fakeInstanceLister{instances: []*db.RunningInstance{
		{ID: "inst-1", ProfileID: "profile-1", PrimaryNodeID: "node-1", Status: db.RunningInstanceStatusRunning, HealthStatus: db.InstanceHealthHealthy, StartedAt: time.Now().Add(-90 * time.Minute)},
		{ID: "inst-stopped", ProfileID: "profile-1", PrimaryNodeID: "node-1", Status: db.RunningInstanceStatusStopped, StartedAt: time.Now().Add(-3 * time.Hour)},
	}}
	api := newTestDashboardAPIWithMetrics(t, nodes, profiles, instances, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/dashboard", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{
		"Running instances",
		"Qwen/Qwen2.5-0.5B-Instruct",
		"vllm",
		`data-instance-id="inst-1"`,
		"status-running",
		"status-healthy",
		"1h 30m",
		"sparkyDashboardRenderAll",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("dashboard body missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, `data-instance-id="inst-stopped"`) {
		t.Errorf("dashboard shows a stopped instance in the Running instances table: %s", body)
	}
}

func TestHandleDashboard_EmptyRunningInstances(t *testing.T) {
	api := newTestDashboardAPIWithMetrics(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/dashboard", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), "No running instances.") {
		t.Errorf("empty-state message missing: %s", rec.Body.String())
	}
}

func TestHandleDashboard_ListProfilesFails(t *testing.T) {
	profiles := &fakeProfileLister{err: errors.New("database unreachable")}
	api := newTestDashboardAPIWithMetrics(t, &fakeNodeLister{}, profiles, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := newAuthenticatedRequest(t, http.MethodGet, "/dashboard", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleDashboard_ListRecentGPUFails(t *testing.T) {
	metricsSvc := &fakeMetricsLister{recentGPUErr: errors.New("database unreachable")}
	api := newTestDashboardAPIWithMetrics(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, metricsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/dashboard", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandleDashboardLiveData_ReturnsJSON(t *testing.T) {
	started := time.Now().Add(-10 * time.Minute)
	inst := "inst-1"
	instances := &fakeInstanceLister{instances: []*db.RunningInstance{
		{ID: inst, Status: db.RunningInstanceStatusRunning, StartedAt: started},
	}}
	metricsSvc := &fakeMetricsLister{recentGPU: []*db.GPUMetric{
		{RecordedAt: started.Add(5 * time.Second), NodeID: "n", GPUIndex: 0, RunningInstanceID: &inst, UtilizationPct: 55, MemoryUsedMB: 400, MemoryTotalMB: 800},
	}}
	api := newTestDashboardAPIWithMetrics(t, &fakeNodeLister{}, &fakeProfileLister{}, instances, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, metricsSvc)

	req := newAuthenticatedRequest(t, http.MethodGet, "/dashboard/live-data", "user-1")
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d (body: %s)", rec.Code, http.StatusOK, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var payload dashboardLiveData
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("response is not valid dashboardLiveData JSON: %v (body: %s)", err, rec.Body.String())
	}
	if len(payload.Instances) != 1 || payload.Instances[0].ID != inst {
		t.Fatalf("unexpected payload: %+v", payload.Instances)
	}
	if got := payload.Instances[0].GPUUtil; len(got) != 1 || got[0] != 55 {
		t.Errorf("GPUUtil = %v, want [55]", got)
	}
	if got := payload.Instances[0].GPUMem; len(got) != 1 || got[0] != 50 {
		t.Errorf("GPUMem = %v, want [50] (400/800*100)", got)
	}
}

func TestHandleDashboardLiveData_Unauthenticated(t *testing.T) {
	api := newTestDashboardAPIWithMetrics(t, &fakeNodeLister{}, &fakeProfileLister{}, &fakeInstanceLister{}, &fakeTransferLister{}, newFakeUserLister(), &fakeAuditLister{}, &fakeUserRoster{}, &fakeSettingsViewer{}, &fakeMetricsLister{})

	req := httptest.NewRequest(http.MethodGet, "/dashboard/live-data", nil)
	rec := httptest.NewRecorder()
	api.Router().ServeHTTP(rec, req)

	if rec.Code != http.StatusFound {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusFound)
	}
}
