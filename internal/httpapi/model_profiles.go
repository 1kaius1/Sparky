// SPDX-License-Identifier: AGPL-3.0-or-later

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/1kaius1/Sparky/internal/db"
	"github.com/1kaius1/Sparky/internal/engines"
	"github.com/1kaius1/Sparky/internal/profiles"
	"github.com/1kaius1/Sparky/internal/rbac"
)

// profileEditor is the subset of *profiles.Service this package needs
// for the create/edit form - CreateParams/UpdateParams are referenced
// directly, same reasoning as nodeRegistrar's use of
// nodes.RegisterNodeParams (Dashboard UI Phase 9): the concrete
// *profiles.Service methods take these struct types, so a
// primitives-only interface signature wouldn't be structurally
// satisfied by them at all. GetProfile backs the edit form's own
// prefill read - unguarded by RBAC like ListProfiles, per that method's
// own doc comment.
type profileEditor interface {
	CreateProfile(ctx context.Context, actor rbac.Actor, params profiles.CreateParams) (*db.Profile, error)
	UpdateProfile(ctx context.Context, actor rbac.Actor, params profiles.UpdateParams) (*db.Profile, error)
	GetProfile(ctx context.Context, id string) (*db.Profile, error)
	DeleteProfile(ctx context.Context, actor rbac.Actor, id string) error

	// CanSetProfileImage and DefaultImageFor back the image field's
	// editable-vs-read-only rendering - see canSetProfileImage below.
	CanSetProfileImage(ctx context.Context, actor rbac.Actor) (bool, error)
	DefaultImageFor(engineType db.ProfileEngineType) (string, error)
}

// profileEngineTypeOptions is every engine type the create/edit form
// offers: the ones with an adapter, vLLM and llama.cpp. "aphrodite" is a
// real value of the database enum but has no adapter, and support for it is
// deferred until after 1.0.0 (PLANNING.md Decisions Log, 2026-10-30), so it is
// not offered rather than offered and then refused. The server-side check
// (internal/engines.ErrUnknownEngineType) still rejects it if submitted by
// hand.
var profileEngineTypeOptions = []string{string(db.ProfileEngineVLLM), string(db.ProfileEngineLlamaCPP)}

// profilesPageData is the Model profiles page's view model - CLAUDE.md
// Frontend Conventions' Model profiles sidebar tier ("Read-only view /
// Developer launch / PowerDev create"). CanManage gates the "New profile"
// link and each row's "Edit" link; CanLaunch gates the Load/Unload
// controls (Dashboard UI Phase 11) - both resolved the same
// non-security-boundary way as the Nodes page's own CanRegister (Phase 9):
// the real enforcement is rbac.CanManageProfiles/CanLaunchInstances,
// checked again inside the Service methods themselves on every
// submission.
type profilesPageData struct {
	Profiles  []profileRow
	CanManage bool
	CanLaunch bool
	// CanViewLogs only decides whether the Logs link is shown - the live log
	// page checks for itself.
	CanViewLogs bool
}

// nonTerminalInstanceStatuses are the running_instances statuses that mean
// a profile already has an active instance - see SCHEMA.md Running
// instances. A stopped/failed instance leaves its profile eligible to
// load again, so those two are deliberately excluded.
var nonTerminalInstanceStatuses = map[db.RunningInstanceStatus]bool{
	db.RunningInstanceStatusStarting: true,
	db.RunningInstanceStatusRunning:  true,
	db.RunningInstanceStatusStopping: true,
}

type profileRow struct {
	ID               string
	Name             string
	ModelRef         string
	EngineType       string
	TargetNode       string
	Port             int
	InstanceStatus   string
	ActiveInstanceID string
	// HealthStatus is empty whenever there's no active instance to report
	// on - distinct from db.InstanceHealthUnknown, which is a real status
	// value (not yet health-checked) an active instance can genuinely
	// have. See SCHEMA.md Running instances' health_status.
	HealthStatus string

	// LastRun describes the profile's most recent finished instance when it
	// has no active one - the only place a failed launch's reason is shown.
	// Nil when the profile has never run or is running now.
	LastRun *lastRunView
}

// lastRunView is a profile's most recent finished instance. Status is
// stopped or failed. LogID is the archived container log, empty when none was
// stored (the viewer is not permitted, or the archive did not go through).
type lastRunView struct {
	Status string
	When   string
	Reason string
	LogID  string
}

// lastRunReasonLimit bounds the failure reason shown on the page; the full
// message and the container's log are on the log page.
const lastRunReasonLimit = 200

// firstLine returns the first line of s, shortened to limit characters.
func firstLine(s string, limit int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if r := []rune(s); len(r) > limit {
		s = string(r[:limit]) + "..."
	}
	return s
}

func (a *API) handleModelProfiles(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	profileList, err := a.profiles.ListProfiles(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list model profiles: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	nodeList, err := a.nodes.ListNodes(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list nodes for model profiles: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	instanceList, err := a.instances.ListInstances(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list running instances for model profiles: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	nodeNames := make(map[string]string, len(nodeList))
	for _, n := range nodeList {
		nodeNames[n.ID] = n.Name
	}

	// A profile can have at most one non-terminal running instance at a
	// time - lifecycle.Service.LoadInstance refuses a second concurrent
	// load for the same profile (ErrAlreadyRunning) - so the last
	// non-terminal instance seen per profile in ListInstances' result is
	// unambiguous, not an arbitrary pick among several.
	activeByProfile := make(map[string]*db.RunningInstance, len(instanceList))
	for _, inst := range instanceList {
		if nonTerminalInstanceStatuses[inst.Status] {
			activeByProfile[inst.ProfileID] = inst
		}
	}

	// ListInstances is newest first, so the first finished instance seen for
	// a profile is its last run. Only a profile with no active instance shows
	// one.
	lastByProfile := make(map[string]*db.RunningInstance, len(instanceList))
	for _, inst := range instanceList {
		if nonTerminalInstanceStatuses[inst.Status] {
			continue
		}
		if _, seen := lastByProfile[inst.ProfileID]; !seen {
			lastByProfile[inst.ProfileID] = inst
		}
	}

	var canManage, canLaunch, canViewLogs bool
	var logIDs map[string]string
	if identity, ok := IdentityFromContext(ctx); ok {
		if actor, err := a.actorFromIdentity(ctx, identity); err == nil {
			canManage = rbac.CanManageProfiles(actor)
			canLaunch = rbac.CanLaunchInstances(actor)
			if rbac.CanViewInstanceLogs(actor) {
				canViewLogs = true
				ids := make([]string, 0, len(lastByProfile))
				for profileID, inst := range lastByProfile {
					if _, active := activeByProfile[profileID]; !active {
						ids = append(ids, inst.ID)
					}
				}
				var err error
				if logIDs, err = a.containerLogs.LatestForInstances(ctx, actor, ids); err != nil {
					// The page still renders without the links.
					a.logger.Printf("httpapi: look up container logs for the profiles page: %v", err)
				}
			}
		}
	}

	rows := make([]profileRow, 0, len(profileList))
	for _, p := range profileList {
		var targetNode string
		if p.TargetNodeID != nil {
			targetNode = nodeNames[*p.TargetNodeID]
		}
		row := profileRow{
			ID:         p.ID,
			Name:       p.Name,
			ModelRef:   p.ModelRef,
			EngineType: string(p.EngineType),
			TargetNode: targetNode,
			Port:       p.Port,
		}
		if active, ok := activeByProfile[p.ID]; ok {
			row.InstanceStatus = string(active.Status)
			row.ActiveInstanceID = active.ID
			// Only meaningful once the instance is actually running - a
			// still-starting instance hasn't reached the periodic health
			// check yet, and showing db.InstanceHealthUnknown for it
			// would read as a real (if uninformative) health verdict
			// rather than "not applicable yet."
			if active.Status == db.RunningInstanceStatusRunning {
				row.HealthStatus = string(active.HealthStatus)
			}
		} else if last, ok := lastByProfile[p.ID]; ok {
			when := last.StartedAt
			if last.StoppedAt != nil {
				when = *last.StoppedAt
			}
			lr := &lastRunView{Status: string(last.Status), When: when.Format("2006-01-02 15:04:05 MST"), LogID: logIDs[last.ID]}
			if last.ErrorMessage != nil {
				lr.Reason = firstLine(*last.ErrorMessage, lastRunReasonLimit)
			}
			row.LastRun = lr
		}
		rows = append(rows, row)
	}

	a.render(w, r, "profiles", "Model profiles", profilesPageData{Profiles: rows, CanManage: canManage, CanLaunch: canLaunch, CanViewLogs: canViewLogs})
}

// profileFormPageData is the create/edit form's view model - IsEdit and
// ProfileID pick the submission URL and title; Error/Form redisplay a
// failed submission with the reason and every previously-typed value
// preserved, same pattern as the node registration form (Dashboard UI
// Phase 9).
type profileFormPageData struct {
	Error       string
	Form        profileFormValues
	Nodes       []nodeOption
	EngineTypes []string
	IsEdit      bool
	ProfileID   string

	// CanSetHostOptions shows the host-level container options (mounts,
	// devices, privileged, ...) - rbac.CanSetHostContainerOptions. For anyone
	// else those inputs are not rendered at all, and an edit keeps what an
	// Admin set (profiles.Service.resolve).
	CanSetHostOptions bool

	// CanSetImage shows the image field as an editable text input -
	// profiles.Service.CanSetProfileImage (Admin, SuperAdmin, or a PowerDev
	// granted manage_profile_image). For anyone else the field is rendered
	// disabled instead (DefaultImage below), and an edit keeps what the
	// profile already has (profiles.Service.resolve).
	CanSetImage bool
	// DefaultImage is the selected engine type's own default container
	// image, shown in the disabled field when Form.Image is empty (create,
	// or a profile that never had a custom image) - CanSetImage false only.
	DefaultImage string
}

type nodeOption struct {
	ID   string
	Name string
}

type profileFormValues struct {
	Name             string
	EngineType       string
	EngineParamsJSON string
	RequiredMemoryGB string
	EngineVersion    string
	Image            string
	TargetNodeID     string
	Port             string

	// Entry is the chosen Node model inventory entry, encoded by
	// encodeEntry (model_ref + quantization + format) - replaces free-typed
	// model_ref/quantization (PLANNING.md's Models redesign PR 9). Empty
	// means none chosen yet.
	Entry string

	// EngineParams holds the selected engine's flag-catalog section
	// submitted/prefilled values, keyed by engines.CatalogEntry.Key - text
	// for every type (a FieldBool's value is "yes"/"" like every other
	// checkbox on this form). Only meaningful when EngineType names an
	// engine with a catalog (see catalogForEngineType) - an engine with no
	// catalog yet keeps using EngineParamsJSON unchanged.
	EngineParams map[string]string

	// EnvText is the environment variables as NAME=value lines. The rest are
	// the container options as the form shows them - text a person types, one
	// entry per line, converted by profile_options_form.go. The group from
	// PIDMode down is the host-level one (CanSetHostOptions).
	EnvText         string
	ShmSizeGB       string
	IPCMode         string
	NetworkMode     string
	EntrypointText  string
	EntrypointClear bool
	MemoryGB        string
	CPUs            string
	Init            bool
	AddHostsText    string
	TmpfsText       string

	PIDMode         string
	Privileged      bool
	MountsText      string
	DevicesText     string
	CapAddText      string
	CapDropText     string
	SecurityOptText string
	UlimitsText     string
}

func (a *API) nodeOptionsForProfileForm(ctx context.Context) ([]nodeOption, error) {
	nodeList, err := a.nodes.ListNodes(ctx)
	if err != nil {
		return nil, err
	}
	opts := make([]nodeOption, 0, len(nodeList))
	for _, n := range nodeList {
		opts = append(opts, nodeOption{ID: n.ID, Name: n.Name})
	}
	return opts, nil
}

func profileFormValuesFromProfile(p *db.Profile) profileFormValues {
	var targetNodeID string
	if p.TargetNodeID != nil {
		targetNodeID = *p.TargetNodeID
	}
	var requiredMemoryGB string
	if p.RequiredMemoryGB != nil {
		requiredMemoryGB = strconv.FormatFloat(*p.RequiredMemoryGB, 'f', -1, 64)
	}
	var engineVersion string
	if p.EngineVersion != nil {
		engineVersion = *p.EngineVersion
	}
	var image string
	if p.Image != nil {
		image = *p.Image
	}
	values := profileFormValues{
		Name:             p.Name,
		EngineType:       string(p.EngineType),
		EngineParamsJSON: string(p.EngineParams),
		RequiredMemoryGB: requiredMemoryGB,
		EngineVersion:    engineVersion,
		Image:            image,
		TargetNodeID:     targetNodeID,
		Port:             strconv.Itoa(p.Port),
		Entry:            encodeEntry(p.ModelRef, p.Quantization, p.Format),
	}
	applyOptionsToForm(&values, p.Env, p.ContainerOptions)
	if catalog, ok := catalogForEngineType(p.EngineType); ok {
		applyCatalogParamsToForm(catalog, &values, p.EngineParams)
	}
	return values
}

// fieldsFromForm converts submitted form values into profiles.Fields,
// parsing the numeric fields (the only checks that belong here - real
// business validation, including EngineParams' own engine-specific
// shape, is profiles.Fields.validate/Service.resolve's job, not this
// handler's). A blank engine_params defaults to "{}" rather than forcing
// every submission to type it out - all of internal/engines' adapters
// treat an empty params object as valid (every field is optional).
func fieldsFromForm(form profileFormValues) (profiles.Fields, error) {
	port, err := strconv.Atoi(form.Port)
	if err != nil {
		return profiles.Fields{}, errors.New("port must be a whole number")
	}

	var requiredMemoryGB *float64
	if strings.TrimSpace(form.RequiredMemoryGB) != "" {
		v, err := strconv.ParseFloat(form.RequiredMemoryGB, 64)
		if err != nil {
			return profiles.Fields{}, errors.New("required_memory_gb must be a number")
		}
		requiredMemoryGB = &v
	}

	var engineParamsRaw json.RawMessage
	if catalog, ok := catalogForEngineType(db.ProfileEngineType(form.EngineType)); ok {
		raw, err := catalogParamsFromForm(catalog, form.EngineParams)
		if err != nil {
			return profiles.Fields{}, err
		}
		engineParamsRaw = raw
	} else {
		raw := form.EngineParamsJSON
		if strings.TrimSpace(raw) == "" {
			raw = "{}"
		}
		engineParamsRaw = json.RawMessage(raw)
	}

	var engineVersion *string
	if trimmed := strings.TrimSpace(form.EngineVersion); trimmed != "" {
		engineVersion = &trimmed
	}

	var image *string
	if trimmed := strings.TrimSpace(form.Image); trimmed != "" {
		image = &trimmed
	}

	modelRef, quantization, format, ok := decodeEntry(form.Entry)
	if !ok {
		return profiles.Fields{}, errors.New("select a model from the target node's inventory")
	}

	env, err := envFromText(form.EnvText)
	if err != nil {
		return profiles.Fields{}, err
	}
	containerOptions, err := containerOptionsFromForm(form)
	if err != nil {
		return profiles.Fields{}, err
	}

	return profiles.Fields{
		Name:             form.Name,
		ModelRef:         modelRef,
		EngineType:       db.ProfileEngineType(form.EngineType),
		EngineParams:     engineParamsRaw,
		Env:              env,
		ContainerOptions: containerOptions,
		RequiredMemoryGB: requiredMemoryGB,
		EngineVersion:    engineVersion,
		Quantization:     quantization,
		Format:           format,
		Image:            image,
		TargetNodeID:     form.TargetNodeID,
		Port:             port,
	}, nil
}

func (a *API) renderProfileFormError(w http.ResponseWriter, r *http.Request, isEdit bool, profileID, errMsg string, form profileFormValues) {
	nodeOpts, err := a.nodeOptionsForProfileForm(r.Context())
	if err != nil {
		a.logger.Printf("httpapi: list nodes for profile form: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	title := "New model profile"
	if isEdit {
		title = "Edit model profile"
	}
	w.WriteHeader(http.StatusBadRequest)
	a.render(w, r, "profile_form", title, profileFormPageData{
		Error: errMsg, Form: form, Nodes: nodeOpts, EngineTypes: profileEngineTypeOptions, IsEdit: isEdit, ProfileID: profileID,
		CanSetHostOptions: a.canSetHostOptions(r.Context()),
		CanSetImage:       a.canSetProfileImage(r.Context()),
		DefaultImage:      a.defaultImageForForm(form.EngineType),
	})
}

// canSetHostOptions reports whether the signed-in viewer may set the
// host-level container options, for the form's sake. An actor that cannot be
// resolved is treated as unable to: the page then simply omits inputs, and the
// service refuses the submission regardless.
func (a *API) canSetHostOptions(ctx context.Context) bool {
	identity, ok := IdentityFromContext(ctx)
	if !ok {
		return false
	}
	actor, err := a.actorFromIdentity(ctx, identity)
	return err == nil && rbac.CanSetHostContainerOptions(actor)
}

// canSetProfileImage reports whether the signed-in viewer may set a custom
// container image, for the form's sake - same self-resolving shape as
// canSetHostOptions, except the real check needs a DB round trip (the
// permission-override lookup for a PowerDev actor), so it goes through
// profileEditor.CanSetProfileImage rather than a bare rbac function. An
// actor that cannot be resolved, or whose override lookup fails, is
// treated as unable to: the field then renders disabled, and the service
// refuses the submission regardless.
func (a *API) canSetProfileImage(ctx context.Context) bool {
	identity, ok := IdentityFromContext(ctx)
	if !ok {
		return false
	}
	actor, err := a.actorFromIdentity(ctx, identity)
	if err != nil {
		return false
	}
	canSet, err := a.profileEditor.CanSetProfileImage(ctx, actor)
	if err != nil {
		a.logger.Printf("httpapi: check manage_profile_image override: %v", err)
		return false
	}
	return canSet
}

// defaultImageForForm resolves the default container image to show in a
// read-only image field, for whichever engine type is selected -
// engineType if non-empty (the submitted/prefilled form value), else the
// first offered engine type (a fresh new-profile GET, matching the
// browser's own default <select> selection). Logs and returns "" on a
// lookup failure - the disabled field then just shows nothing, better than
// failing the whole page render over a cosmetic default.
func (a *API) defaultImageForForm(engineType string) string {
	if engineType == "" && len(profileEngineTypeOptions) > 0 {
		engineType = profileEngineTypeOptions[0]
	}
	image, err := a.profileEditor.DefaultImageFor(db.ProfileEngineType(engineType))
	if err != nil {
		a.logger.Printf("httpapi: resolve default image for engine type %s: %v", engineType, err)
		return ""
	}
	return image
}

func (a *API) handleNewProfileForm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	identity, ok := IdentityFromContext(ctx)
	if !ok {
		// RequireSession already guarantees this - defensive only.
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "no session")
		return
	}
	actor, err := a.actorFromIdentity(ctx, identity)
	if err != nil {
		a.logger.Printf("httpapi: resolve actor for new-profile form: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !rbac.CanManageProfiles(actor) {
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "power_dev tier required")
		return
	}

	nodeOpts, err := a.nodeOptionsForProfileForm(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list nodes for profile form: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	a.render(w, r, "profile_form", "New model profile", profileFormPageData{
		Nodes: nodeOpts, EngineTypes: profileEngineTypeOptions,
		CanSetHostOptions: rbac.CanSetHostContainerOptions(actor),
		CanSetImage:       a.canSetProfileImage(ctx),
		DefaultImage:      a.defaultImageForForm(""),
	})
}

func (a *API) handleEditProfileForm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	identity, ok := IdentityFromContext(ctx)
	if !ok {
		// RequireSession already guarantees this - defensive only.
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "no session")
		return
	}
	actor, err := a.actorFromIdentity(ctx, identity)
	if err != nil {
		a.logger.Printf("httpapi: resolve actor for edit-profile form: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !rbac.CanManageProfiles(actor) {
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "power_dev tier required")
		return
	}

	id := chi.URLParam(r, "id")
	p, err := a.profileEditor.GetProfile(ctx, id)
	switch {
	case errors.Is(err, db.ErrProfileNotFound):
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "model profile not found")
		return
	case err != nil:
		a.logger.Printf("httpapi: get model profile %s: %v", id, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	nodeOpts, err := a.nodeOptionsForProfileForm(ctx)
	if err != nil {
		a.logger.Printf("httpapi: list nodes for profile form: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	a.render(w, r, "profile_form", "Edit model profile", profileFormPageData{
		Form: profileFormValuesFromProfile(p), Nodes: nodeOpts, EngineTypes: profileEngineTypeOptions,
		IsEdit: true, ProfileID: id,
		CanSetHostOptions: rbac.CanSetHostContainerOptions(actor),
		CanSetImage:       a.canSetProfileImage(ctx),
		DefaultImage:      a.defaultImageForForm(string(p.EngineType)),
	})
}

func (a *API) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	identity, ok := IdentityFromContext(ctx)
	if !ok {
		// RequireSession already guarantees this - defensive only.
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "no session")
		return
	}

	if err := r.ParseForm(); err != nil {
		a.renderProfileFormError(w, r, false, "", "invalid form submission", profileFormValues{})
		return
	}
	form := readProfileForm(r)

	fields, err := fieldsFromForm(form)
	if err != nil {
		a.renderProfileFormError(w, r, false, "", err.Error(), form)
		return
	}

	actor, err := a.actorFromIdentity(ctx, identity)
	if err != nil {
		a.logger.Printf("httpapi: resolve actor for create profile: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	_, err = a.profileEditor.CreateProfile(ctx, actor, profiles.CreateParams{Fields: fields})
	switch {
	case errors.Is(err, rbac.ErrNotPermitted):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "power_dev tier required")
		return
	case errors.Is(err, profiles.ErrInvalidProfile):
		a.renderProfileFormError(w, r, false, "", err.Error(), form)
		return
	case err != nil:
		a.logger.Printf("httpapi: create model profile: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/profiles", http.StatusSeeOther)
}

func (a *API) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	identity, ok := IdentityFromContext(ctx)
	if !ok {
		// RequireSession already guarantees this - defensive only.
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "no session")
		return
	}

	id := chi.URLParam(r, "id")

	if err := r.ParseForm(); err != nil {
		a.renderProfileFormError(w, r, true, id, "invalid form submission", profileFormValues{})
		return
	}
	form := readProfileForm(r)

	fields, err := fieldsFromForm(form)
	if err != nil {
		a.renderProfileFormError(w, r, true, id, err.Error(), form)
		return
	}

	actor, err := a.actorFromIdentity(ctx, identity)
	if err != nil {
		a.logger.Printf("httpapi: resolve actor for update profile: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	_, err = a.profileEditor.UpdateProfile(ctx, actor, profiles.UpdateParams{ID: id, Fields: fields})
	switch {
	case errors.Is(err, rbac.ErrNotPermitted):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "power_dev tier required")
		return
	case errors.Is(err, db.ErrProfileNotFound):
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "model profile not found")
		return
	case errors.Is(err, profiles.ErrInvalidProfile):
		a.renderProfileFormError(w, r, true, id, err.Error(), form)
		return
	case err != nil:
		a.logger.Printf("httpapi: update model profile %s: %v", id, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	http.Redirect(w, r, "/profiles", http.StatusSeeOther)
}

// profileInventoryOption is one choosable entry in the create/edit form's
// target-node-driven model picker.
type profileInventoryOption struct {
	Value    string
	Label    string
	Selected bool
}

// profileInventoryOptionsData is the "profile_inventory_options" partial's
// view model - NodeID empty means no node chosen yet (the form's initial
// state before a node is picked); Empty means a node is chosen but its
// Inventory has nothing usable.
type profileInventoryOptionsData struct {
	NodeID  string
	Options []profileInventoryOption
	Empty   bool
}

// handleProfileInventoryOptions is GET /profiles/inventory-options -
// rendered into the create/edit form whenever target_node_id changes (and
// once on initial page load, via hx-trigger="load"). Only a node's
// present-status entries are offered - the same ones Service.resolve will
// actually accept. entry (falling back to prefill_entry, the value the
// form was opened with) is pre-selected when it still matches one of this
// node's own entries - same prefill/live-value pattern as
// handlePeerOptions.
func (a *API) handleProfileInventoryOptions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	identity, ok := IdentityFromContext(ctx)
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "no session")
		return
	}
	actor, err := a.actorFromIdentity(ctx, identity)
	if err != nil {
		a.logger.Printf("httpapi: resolve actor for profile inventory options: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !rbac.CanManageProfiles(actor) {
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "power_dev tier required")
		return
	}

	q := r.URL.Query()
	nodeID := q.Get("target_node_id")
	if nodeID == "" {
		a.renderPartial(w, "profile_inventory_options", profileInventoryOptionsData{})
		return
	}
	entry := q.Get("entry")
	if entry == "" {
		entry = q.Get("prefill_entry")
	}

	entries, err := a.inventory.ListByNode(ctx, nodeID)
	if err != nil {
		a.logger.Printf("httpapi: list inventory for profile form: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	data := profileInventoryOptionsData{NodeID: nodeID}
	for _, e := range entries {
		if e.Status != db.InventoryStatusPresent {
			continue
		}
		value := encodeEntry(e.ModelRef, e.Quantization, e.Format)
		data.Options = append(data.Options, profileInventoryOption{
			Value: value, Label: e.ModelRef + " - " + e.Quantization + " (" + string(e.Format) + ")", Selected: value == entry,
		})
	}
	data.Empty = len(data.Options) == 0
	a.renderPartial(w, "profile_inventory_options", data)
}

// catalogFieldTypeName names an engines.FieldType for the template -
// html/template can't easily compare against the package's own int
// constants from page data, so the partial branches on this string instead.
func catalogFieldTypeName(t engines.FieldType) string {
	switch t {
	case engines.FieldInt:
		return "int"
	case engines.FieldFloat:
		return "float"
	case engines.FieldBool:
		return "bool"
	case engines.FieldEnum:
		return "enum"
	case engines.FieldStringList:
		return "stringlist"
	default:
		return "string"
	}
}

// catalogEntryView is one engines.CatalogEntry plus its current
// submitted/prefilled form value, for the "profile_engine_params_section"
// partial.
type catalogEntryView struct {
	Key           string
	Flag          string
	TypeName      string
	Help          string
	Default       string
	EnumChoices   []string
	HasNoneChoice bool
	Value         string
}

// catalogGroupView is one of the selected engine's catalog groups, rendered
// as one <details> section - Open is true only for the group holding that
// engine's longest-confirmed keys (vLLM's ModelConfig; llama.cpp's Common
// params - see defaultOpenCatalogGroup), every other group starts collapsed,
// since even llama.cpp's smaller, 3-group catalog shown fully open by
// default would be a lot of inputs on every page load (a deliberate
// divergence from the sidebar's own "always open" convention for a short
// nav list - see .claude/rules/frontend.md).
type catalogGroupView struct {
	Name    string
	Open    bool
	Entries []catalogEntryView
}

// profileEngineParamsSectionData is the "profile_engine_params_section"
// partial's view model - a non-empty Groups means the selected engine type
// has a catalog (see catalogForEngineType) and the partial renders it;
// otherwise it falls back to the plain EngineParamsJSON textarea, the same
// path every engine used before any catalog existed.
type profileEngineParamsSectionData struct {
	EngineType       string
	Groups           []catalogGroupView
	ExtraArgsValue   string
	EngineParamsJSON string
}

// defaultOpenCatalogGroup names, per engine type, the one catalog group that
// starts open - see catalogGroupView's own doc comment for why only one.
var defaultOpenCatalogGroup = map[db.ProfileEngineType]string{
	db.ProfileEngineVLLM:     "ModelConfig",
	db.ProfileEngineLlamaCPP: "Common params",
}

// catalogGroupsForEngineType mirrors catalogForEngineType, returning the
// same engine's own group ordering (VLLMCatalogGroups/LlamaCPPCatalogGroups)
// instead of its flat catalog.
func catalogGroupsForEngineType(engineType db.ProfileEngineType) ([]string, bool) {
	switch engineType {
	case db.ProfileEngineVLLM:
		return engines.VLLMCatalogGroups(), true
	case db.ProfileEngineLlamaCPP:
		return engines.LlamaCPPCatalogGroups(), true
	default:
		return nil, false
	}
}

func catalogGroupViews(engineType db.ProfileEngineType, catalog []engines.CatalogEntry, groupOrder []string, values map[string]string) []catalogGroupView {
	byGroup := make(map[string][]catalogEntryView)
	for _, e := range catalog {
		byGroup[e.Group] = append(byGroup[e.Group], catalogEntryView{
			Key: e.Key, Flag: e.Flag, TypeName: catalogFieldTypeName(e.Type),
			Help: e.Help, Default: e.Default, EnumChoices: e.EnumChoices,
			HasNoneChoice: e.HasNoneChoice, Value: values[e.Key],
		})
	}
	openGroup := defaultOpenCatalogGroup[engineType]
	groups := make([]catalogGroupView, 0, len(groupOrder))
	for _, name := range groupOrder {
		groups = append(groups, catalogGroupView{Name: name, Open: name == openGroup, Entries: byGroup[name]})
	}
	return groups
}

// handleProfileEngineParamsSection is GET /profiles/engine-params-section -
// rendered into the create/edit form whenever engine_type changes (and once
// on initial page load, via hx-trigger="load"), the same pattern
// handleProfileInventoryOptions already uses for target_node_id. An engine
// type with a catalog (see catalogForEngineType) renders one <details> per
// catalog group; any other engine type renders the unchanged raw
// engine_params textarea, prefilled from prefill_engine_params on the
// initial load only - an engine-type change does not try to carry values
// across different flag vocabularies, the same reasoning the node-change
// case already accepts for the model picker.
func (a *API) handleProfileEngineParamsSection(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	identity, ok := IdentityFromContext(ctx)
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "no session")
		return
	}
	actor, err := a.actorFromIdentity(ctx, identity)
	if err != nil {
		a.logger.Printf("httpapi: resolve actor for profile engine params section: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !rbac.CanManageProfiles(actor) {
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "power_dev tier required")
		return
	}

	q := r.URL.Query()
	engineType := db.ProfileEngineType(q.Get("engine_type"))

	catalog, ok := catalogForEngineType(engineType)
	if !ok {
		a.renderPartial(w, "profile_engine_params_section", profileEngineParamsSectionData{
			EngineType: string(engineType), EngineParamsJSON: q.Get("prefill_engine_params"),
		})
		return
	}
	groupOrder, _ := catalogGroupsForEngineType(engineType)

	values := make(map[string]string, len(catalog))
	if prefill := q.Get("prefill_engine_params"); prefill != "" {
		var form profileFormValues
		applyCatalogParamsToForm(catalog, &form, json.RawMessage(prefill))
		values = form.EngineParams
	}
	a.renderPartial(w, "profile_engine_params_section", profileEngineParamsSectionData{
		EngineType: string(engineType), Groups: catalogGroupViews(engineType, catalog, groupOrder, values), ExtraArgsValue: values["extra_args"],
	})
}

// handleDeleteProfile is POST /profiles/{id}/delete - the HTTP layer
// profiles.Service.DeleteProfile was always missing (PLANNING.md's Models
// redesign PR 9): the service method itself, its rbac.CanManageProfiles
// gate, and its "deleted_profile" audit write all already existed.
func (a *API) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	identity, ok := IdentityFromContext(ctx)
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "no session")
		return
	}
	actor, err := a.actorFromIdentity(ctx, identity)
	if err != nil {
		a.logger.Printf("httpapi: resolve actor for delete profile: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	id := chi.URLParam(r, "id")
	err = a.profileEditor.DeleteProfile(ctx, actor, id)
	switch {
	case err == nil:
		http.Redirect(w, r, "/profiles", http.StatusSeeOther)
	case errors.Is(err, rbac.ErrNotPermitted):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", "power_dev tier required")
	case errors.Is(err, db.ErrProfileNotFound):
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "model profile not found")
	default:
		a.logger.Printf("httpapi: delete model profile %s: %v", id, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}
