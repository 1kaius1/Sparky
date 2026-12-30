// SPDX-License-Identifier: AGPL-3.0-or-later

package nodes

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/1kaius1/Sparky/internal/agentproto"
	"github.com/1kaius1/Sparky/internal/auth"
	"github.com/1kaius1/Sparky/internal/db"
	"github.com/1kaius1/Sparky/internal/rbac"
)

// nodeStore is the subset of *db.NodeRepository this package needs,
// narrow enough to fake in tests without a real Postgres instance - same
// pattern as internal/rbac's userStore.
type nodeStore interface {
	Create(ctx context.Context, name, hostname, ipAddress string, runtimeBackend db.RuntimeBackend, gpuMemoryGB, cpuMemoryGB float64, isUnifiedMemory bool, registeredBy *string, bearerTokenHash string) (*db.Node, error)
	List(ctx context.Context) ([]*db.Node, error)
	FindByID(ctx context.Context, id string) (*db.Node, error)
	SetDefaultTransferInterface(ctx context.Context, nodeID string, interfaceName *string) error
	SetComment(ctx context.Context, nodeID string, comment, updatedBy *string, updatedAt time.Time) error
	SetMemoryReservedGB(ctx context.Context, nodeID string, gb float64) error
}

// interfaceStore is the subset of *db.NodeNetworkInterfaceRepository this
// package needs.
type interfaceStore interface {
	ReplaceForNode(ctx context.Context, nodeID string, interfaces []db.NodeNetworkInterface) error
	ListByNode(ctx context.Context, nodeID string) ([]*db.NodeNetworkInterface, error)
}

// dispatcher is the subset of *agentconn.Registry this package needs to
// reach a node's agent.
type dispatcher interface {
	Connected(nodeID string) bool
	Send(ctx context.Context, nodeID string, env agentproto.Envelope) error
}

// tokenGenerator is the subset of internal/auth's node token helpers this
// package needs, narrow enough to fake in tests so a unit test never
// depends on a real random source.
type tokenGenerator func() (string, error)

// auditRecorder is the subset of *audit.Recorder this package needs -
// same pattern as internal/rbac's auditRecorder.
type auditRecorder interface {
	Record(ctx context.Context, actorID *string, isSuperAdminAction bool, action, objectType, objectID string, detail map[string]any) error
}

// Service is the Node registry's orchestration layer: check the rule,
// validate the input, then persist and audit. See CLAUDE.md's Handler ->
// Service Layer -> Repository pattern - callers should never call
// NodeRepository.Create directly; this is the only path a new node
// registration should take.
type Service struct {
	nodes         nodeStore
	interfaces    interfaceStore
	dispatch      dispatcher
	audit         auditRecorder
	generateToken tokenGenerator
	logger        *log.Logger
}

// NewService constructs a Service, generating each node's bearer token
// with internal/auth.GenerateNodeToken.
// logger is used only by HandleReportInterfaces, which - as an
// agentconn.OnMessageFunc - has no return value to propagate an error
// through.
func NewService(nodes nodeStore, interfaces interfaceStore, dispatch dispatcher, audit auditRecorder, logger *log.Logger) *Service {
	return &Service{nodes: nodes, interfaces: interfaces, dispatch: dispatch, audit: audit, generateToken: auth.GenerateNodeToken, logger: logger}
}

// RegisterNode registers a new compute node, if actor is permitted to -
// see rbac.CanManageNodes. A permitted registration is always audited
// ("registered_node" - see SCHEMA.md Audit log) after it persists,
// including when actor is the SuperAdmin - see ARCHITECTURE.md's "no
// exceptions" audit guarantee.
//
// The returned bearer token is plaintext and shown here only once - only
// its hash is persisted (SCHEMA.md Nodes' bearer_token_hash). The caller
// is responsible for surfacing it to the Admin (e.g. for
// SPARKY_BEARER_TOKEN, per docs/AGENT.md Configuration) and must not log
// or store it anywhere else.
func (s *Service) RegisterNode(ctx context.Context, actor rbac.Actor, params RegisterNodeParams) (node *db.Node, bearerToken string, err error) {
	if !rbac.CanManageNodes(actor) {
		return nil, "", rbac.ErrNotPermitted
	}

	if err := params.validate(); err != nil {
		return nil, "", err
	}

	var registeredBy *string
	if !actor.IsSuperAdmin {
		registeredBy = &actor.UserID
	}

	token, err := s.generateToken()
	if err != nil {
		return nil, "", fmt.Errorf("generate bearer token: %w", err)
	}

	n, err := s.nodes.Create(ctx, params.Name, params.Hostname, params.IPAddress,
		params.RuntimeBackend, params.GPUMemoryGB, params.CPUMemoryGB, params.IsUnifiedMemory, registeredBy,
		auth.HashNodeToken(token))
	if err != nil {
		return nil, "", fmt.Errorf("create node: %w", err)
	}

	detail := map[string]any{
		"name":            n.Name,
		"runtime_backend": string(n.RuntimeBackend),
	}
	if err := s.audit.Record(ctx, registeredBy, actor.IsSuperAdmin, "registered_node", "node", n.ID, detail); err != nil {
		return nil, "", fmt.Errorf("record audit: %w", err)
	}
	return n, token, nil
}

// ListNodes returns every registered node - unguarded by RBAC, since
// viewing the node registry is available at the lowest tier (CLAUDE.md
// Frontend Conventions, Nodes' sidebar tier "Read-only view"). Read/view
// actions are also never audited - see ARCHITECTURE.md Audit Log.
func (s *Service) ListNodes(ctx context.Context) ([]*db.Node, error) {
	nodes, err := s.nodes.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list nodes: %w", err)
	}
	return nodes, nil
}

// ErrNodeNotConnected is returned by RescanInterfaces when the node has no
// live agent connection.
var ErrNodeNotConnected = errors.New("node is not connected")

// ErrUnknownInterface is returned by SetDefaultTransferInterface when the
// named interface is not among those the node currently reports.
var ErrUnknownInterface = errors.New("node does not report that interface")

// GetNode returns one node, or db.ErrNodeNotFound - unguarded, same
// reasoning as ListNodes.
func (s *Service) GetNode(ctx context.Context, id string) (*db.Node, error) {
	n, err := s.nodes.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return n, nil
}

// ListInterfaces returns a node's currently reported network interfaces -
// unguarded, same reasoning as ListNodes.
func (s *Service) ListInterfaces(ctx context.Context, nodeID string) ([]*db.NodeNetworkInterface, error) {
	ifaces, err := s.interfaces.ListByNode(ctx, nodeID)
	if err != nil {
		return nil, fmt.Errorf("list interfaces for node %s: %w", nodeID, err)
	}
	return ifaces, nil
}

const (
	maxReportedInterfaces = 64
	maxInterfaceNameLen   = 64
)

var interfaceNamePattern = regexp.MustCompile(`^[A-Za-z0-9._:@-]+$`)

// HandleReportInterfaces implements agentconn.OnMessageFunc for
// agentproto.TypeReportInterfaces: an agent-authenticated system report,
// same category as an agent_status update, so unguarded and unaudited
// (nobody "did" anything). nodeID is the sending connection's
// authenticated identity, never a wire value. The report replaces the
// node's whole interface set. Entries are validated because the reported
// IP is later what a peer dials: a name outside a conservative charset or
// an unparseable IP is skipped, duplicates keep the first, and the count
// is capped - one bad entry never discards the rest of the report.
func (s *Service) HandleReportInterfaces(nodeID string, env agentproto.Envelope) {
	if env.Type != agentproto.TypeReportInterfaces {
		return
	}
	var report agentproto.ReportInterfaces
	if err := env.DecodePayload(&report); err != nil {
		s.logger.Printf("nodes: node %s sent a malformed report_interfaces: %v", nodeID, err)
		return
	}

	seen := make(map[string]bool)
	var valid []db.NodeNetworkInterface
	for _, i := range report.Interfaces {
		if len(valid) >= maxReportedInterfaces {
			s.logger.Printf("nodes: node %s reported more than %d interfaces - ignoring the rest", nodeID, maxReportedInterfaces)
			break
		}
		ip := net.ParseIP(i.IPAddress)
		switch {
		case i.Name == "" || len(i.Name) > maxInterfaceNameLen || !interfaceNamePattern.MatchString(i.Name):
			s.logger.Printf("nodes: node %s reported an interface with an invalid name - skipping it", nodeID)
			continue
		case ip == nil:
			s.logger.Printf("nodes: node %s reported interface %q with an invalid IP - skipping it", nodeID, i.Name)
			continue
		case seen[i.Name]:
			continue
		case i.LinkSpeedMbps != nil && *i.LinkSpeedMbps <= 0:
			i.LinkSpeedMbps = nil
		}
		seen[i.Name] = true
		valid = append(valid, db.NodeNetworkInterface{NodeID: nodeID, InterfaceName: i.Name, IPAddress: ip.String(), LinkSpeedMbps: i.LinkSpeedMbps})
	}

	if err := s.interfaces.ReplaceForNode(context.Background(), nodeID, valid); err != nil {
		s.logger.Printf("nodes: store interfaces for node %s: %v", nodeID, err)
	}
}

// RescanInterfaces asks a node's agent to re-enumerate and re-report its
// interfaces. Gated by rbac.CanManageNodes. Not audited: it changes no
// state by itself - the agent's report_interfaces answer refreshes a
// derived, agent-reported list, the same category as the report an agent
// already sends on every connect.
func (s *Service) RescanInterfaces(ctx context.Context, actor rbac.Actor, nodeID string) error {
	if !rbac.CanManageNodes(actor) {
		return rbac.ErrNotPermitted
	}
	if !s.dispatch.Connected(nodeID) {
		return ErrNodeNotConnected
	}
	env, err := agentproto.NewEnvelope(agentproto.TypeRescanInterfaces, "", agentproto.RescanInterfaces{})
	if err != nil {
		return fmt.Errorf("build rescan_interfaces envelope: %w", err)
	}
	if err := s.dispatch.Send(ctx, nodeID, env); err != nil {
		return fmt.Errorf("dispatch rescan_interfaces to node %s: %w", nodeID, err)
	}
	return nil
}

// SetDefaultTransferInterface records which of a node's reported
// interfaces peer-to-peer transfers use by default. interfaceName "" clears
// it back to "Fastest" (auto-pick by link speed). A non-empty name must be
// among the interfaces the node currently reports (ErrUnknownInterface
// otherwise) - the column has no FK by design, so this Go check is the
// only guard. Gated by rbac.CanManageNodes and always audited
// ("set_default_transfer_interface", including for the SuperAdmin).
func (s *Service) SetDefaultTransferInterface(ctx context.Context, actor rbac.Actor, nodeID, interfaceName string) error {
	if !rbac.CanManageNodes(actor) {
		return rbac.ErrNotPermitted
	}
	if _, err := s.nodes.FindByID(ctx, nodeID); err != nil {
		return err
	}

	var name *string
	if interfaceName != "" {
		ifaces, err := s.interfaces.ListByNode(ctx, nodeID)
		if err != nil {
			return fmt.Errorf("list interfaces for node %s: %w", nodeID, err)
		}
		known := false
		for _, i := range ifaces {
			if i.InterfaceName == interfaceName {
				known = true
				break
			}
		}
		if !known {
			return ErrUnknownInterface
		}
		name = &interfaceName
	}

	if err := s.nodes.SetDefaultTransferInterface(ctx, nodeID, name); err != nil {
		return fmt.Errorf("set default transfer interface: %w", err)
	}

	var actorID *string
	if !actor.IsSuperAdmin {
		actorID = &actor.UserID
	}
	detail := map[string]any{"default_transfer_interface": interfaceName}
	if err := s.audit.Record(ctx, actorID, actor.IsSuperAdmin, "set_default_transfer_interface", "node", nodeID, detail); err != nil {
		return fmt.Errorf("record audit: %w", err)
	}
	return nil
}

// SetComment records a free-text operator note on a node - e.g. which
// team/model is currently using it - ahead of (and independent from) the
// future profile-locking/scheduling system (PLANNING.md Future Ideas).
// comment "" clears it back to unset. Gated by rbac.CanEditNodeComment -
// deliberately broader than rbac.CanManageNodes, since this is
// informational annotation, not infrastructure configuration. comment_
// updated_by/comment_updated_at are stamped on every change, including a
// clear, so "who last touched this and when" is never stale. Always
// audited ("set_node_comment"), including for the SuperAdmin - see
// ARCHITECTURE.md's "no exceptions" audit guarantee.
func (s *Service) SetComment(ctx context.Context, actor rbac.Actor, nodeID, comment string) error {
	if !rbac.CanEditNodeComment(actor) {
		return rbac.ErrNotPermitted
	}
	if _, err := s.nodes.FindByID(ctx, nodeID); err != nil {
		return err
	}

	comment = strings.TrimSpace(comment)
	if len(comment) > maxCommentLen {
		return ErrCommentTooLong
	}

	var value *string
	if comment != "" {
		value = &comment
	}

	var actorID *string
	if !actor.IsSuperAdmin {
		actorID = &actor.UserID
	}
	now := time.Now().UTC()

	if err := s.nodes.SetComment(ctx, nodeID, value, actorID, now); err != nil {
		return fmt.Errorf("set comment for node %s: %w", nodeID, err)
	}

	detail := map[string]any{"comment": comment}
	if err := s.audit.Record(ctx, actorID, actor.IsSuperAdmin, "set_node_comment", "node", nodeID, detail); err != nil {
		return fmt.Errorf("record audit: %w", err)
	}
	return nil
}

// SetMemoryReservedGB records how much of a unified-memory node's shared
// memory pool a container launch must leave for other GPU-using
// applications on the node - see SCHEMA.md Nodes' memory_reserved_gb.
// Unlike IsUnifiedMemory itself (a hardware fact, frozen at registration),
// this is an operational tuning knob an Admin can revisit after the node
// has been in use. Gated by rbac.CanManageNodes - the same Admin-only floor
// as the rest of this table's infrastructure configuration, not the
// broader rbac.CanEditNodeComment floor SetComment uses. Rejects a
// positive reservation on a node that is not IsUnifiedMemory (the setting
// would not mean anything coherent there, same posture as
// internal/profiles.Service's bare-metal + container-options rejection)
// and rejects a reservation at or above the node's own GPUMemoryGB
// (leaving nothing for a launch to use). Always audited
// ("set_node_memory_reservation"), including for the SuperAdmin.
func (s *Service) SetMemoryReservedGB(ctx context.Context, actor rbac.Actor, nodeID string, gb float64) error {
	if !rbac.CanManageNodes(actor) {
		return rbac.ErrNotPermitted
	}
	node, err := s.nodes.FindByID(ctx, nodeID)
	if err != nil {
		return err
	}

	if gb < 0 {
		return fmt.Errorf("%w: memory_reserved_gb must not be negative", ErrInvalidNode)
	}
	if gb > 0 && !node.IsUnifiedMemory {
		return fmt.Errorf("%w: memory_reserved_gb only applies to a unified-memory node", ErrInvalidNode)
	}
	if gb >= node.GPUMemoryGB {
		return fmt.Errorf("%w: memory_reserved_gb must leave some of the node's %.0f GB for a launch to use", ErrInvalidNode, node.GPUMemoryGB)
	}

	if err := s.nodes.SetMemoryReservedGB(ctx, nodeID, gb); err != nil {
		return fmt.Errorf("set memory_reserved_gb for node %s: %w", nodeID, err)
	}

	var actorID *string
	if !actor.IsSuperAdmin {
		actorID = &actor.UserID
	}
	detail := map[string]any{"memory_reserved_gb": gb}
	if err := s.audit.Record(ctx, actorID, actor.IsSuperAdmin, "set_node_memory_reservation", "node", nodeID, detail); err != nil {
		return fmt.Errorf("record audit: %w", err)
	}
	return nil
}

// ErrNoInterfaces is returned by ResolveTransferSource when the node has
// reported no usable network interface at all.
var ErrNoInterfaces = errors.New("node has reported no network interfaces")

// TransferSource is the interface a peer transfer will pull from - Name is
// the reported interface name, IPAddress what the destination dials.
type TransferSource struct {
	Name      string
	IPAddress string
}

// ResolveTransferSource picks which of a node's reported interfaces a
// peer-to-peer transfer pulls from. Precedence: an explicit per-transfer
// override (must be a currently reported interface, else
// ErrUnknownInterface - never silently substituted), then the node's
// configured default_transfer_interface if it is still reported, then
// "Fastest": the highest reported link speed (ties broken by name so the
// choice is deterministic). An interface with an unknown speed is never a
// Fastest candidate - unless no interface reports a speed at all, in
// which case the first by name is used rather than failing the transfer
// outright (e.g. a Wi-Fi-only lab node). No benchmarking is done.
func (s *Service) ResolveTransferSource(ctx context.Context, nodeID, override string) (TransferSource, error) {
	node, err := s.nodes.FindByID(ctx, nodeID)
	if err != nil {
		return TransferSource{}, err
	}
	ifaces, err := s.interfaces.ListByNode(ctx, nodeID)
	if err != nil {
		return TransferSource{}, fmt.Errorf("list interfaces for node %s: %w", nodeID, err)
	}
	if len(ifaces) == 0 {
		return TransferSource{}, ErrNoInterfaces
	}
	sorted := append([]*db.NodeNetworkInterface(nil), ifaces...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].InterfaceName < sorted[j].InterfaceName })

	find := func(name string) *db.NodeNetworkInterface {
		for _, i := range sorted {
			if i.InterfaceName == name {
				return i
			}
		}
		return nil
	}
	pick := func(i *db.NodeNetworkInterface) TransferSource {
		return TransferSource{Name: i.InterfaceName, IPAddress: i.IPAddress}
	}

	if override != "" {
		if i := find(override); i != nil {
			return pick(i), nil
		}
		return TransferSource{}, ErrUnknownInterface
	}
	if node.DefaultTransferInterface != nil {
		if i := find(*node.DefaultTransferInterface); i != nil {
			return pick(i), nil
		}
	}

	var fastest *db.NodeNetworkInterface
	for _, i := range sorted {
		if i.LinkSpeedMbps == nil {
			continue
		}
		if fastest == nil || *i.LinkSpeedMbps > *fastest.LinkSpeedMbps {
			fastest = i
		}
	}
	if fastest == nil {
		fastest = sorted[0]
	}
	return pick(fastest), nil
}
