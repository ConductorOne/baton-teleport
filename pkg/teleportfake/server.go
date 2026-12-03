package teleportfake

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"sort"
	"strconv"
	"sync"
	"testing"

	"github.com/gravitational/teleport/api/client/proto"
	userspb "github.com/gravitational/teleport/api/gen/proto/go/teleport/users/v1"
	"github.com/gravitational/teleport/api/trail"
	"github.com/gravitational/teleport/api/types"
	"github.com/gravitational/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/types/known/emptypb"

	"github.com/conductorone/baton-teleport/pkg/client"
)

const (
	clusterName   = "fake-cluster"
	serverVersion = "18.0.0"
	defaultPage   = 100
)

type Server struct {
	addr         string
	identityPath string
	grpcServer   *grpc.Server

	mu       sync.Mutex
	revision int
	users    map[string]*types.UserV2
	roles    map[string]*types.RoleV6
	updates  []*types.UserV2
}

func Start(t *testing.T) *Server {
	t.Helper()

	ca, err := newCert("fake-ca", kindCA, nil)
	if err != nil {
		t.Fatalf("create CA: %v", err)
	}
	serverPair, err := newCert("fake-server", kindServer, ca)
	if err != nil {
		t.Fatalf("create server certificate: %v", err)
	}
	clientPair, err := newCert(identityName, kindClient, ca)
	if err != nil {
		t.Fatalf("create client certificate: %v", err)
	}

	identityPath, err := writeIdentityFile(t.TempDir(), ca, clientPair)
	if err != nil {
		t.Fatalf("write identity file: %v", err)
	}

	tlsPair, err := tls.X509KeyPair(serverPair.certPEM, serverPair.keyPEM)
	if err != nil {
		t.Fatalf("load server key pair: %v", err)
	}
	clientCAs := x509.NewCertPool()
	clientCAs.AddCert(ca.cert)

	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	s := &Server{
		addr:         listener.Addr().String(),
		identityPath: identityPath,
		users:        map[string]*types.UserV2{},
		roles:        map[string]*types.RoleV6{},
		grpcServer: grpc.NewServer(grpc.Creds(credentials.NewTLS(&tls.Config{
			Certificates: []tls.Certificate{tlsPair},
			ClientCAs:    clientCAs,
			ClientAuth:   tls.RequireAndVerifyClientCert,
			MinVersion:   tls.VersionTLS12,
		}))),
	}
	proto.RegisterAuthServiceServer(s.grpcServer, authService{s: s})
	userspb.RegisterUsersServiceServer(s.grpcServer, usersService{s: s})

	go func() {
		_ = s.grpcServer.Serve(listener)
	}()
	t.Cleanup(s.grpcServer.Stop)

	return s
}

func (s *Server) Addr() string {
	return s.addr
}

func (s *Server) IdentityPath() string {
	return s.identityPath
}

func (s *Server) NewClient(t *testing.T) *client.TeleportClient {
	t.Helper()

	c, err := client.New(context.Background(), s.addr, s.identityPath, "")
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })

	return c
}

func (s *Server) AddRole(name, description string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	role := &types.RoleV6{
		Kind:     types.KindRole,
		Version:  types.V7,
		Metadata: types.Metadata{Name: name, Description: description},
	}
	s.roles[name] = role
	s.stampRevision(&role.Metadata)
}

func (s *Server) AddUser(name string, roles []string, traits map[string][]string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	user := &types.UserV2{
		Kind:     types.KindUser,
		Version:  types.V2,
		Metadata: types.Metadata{Name: name},
		Spec:     types.UserSpecV2{Roles: roles, Traits: traits},
	}
	s.users[name] = user
	s.stampRevision(&user.Metadata)
}

func (s *Server) AddSSOUser(name string, roles []string) {
	s.AddUser(name, roles, nil)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.users[name].Spec.CreatedBy.Connector = &types.ConnectorRef{Type: "github", ID: "github", Identity: name}
}

func (s *Server) User(name string) (types.User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	user, ok := s.users[name]
	if !ok {
		return nil, false
	}
	return user.DeepCopy(), true
}

func (s *Server) UpdateCalls() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return len(s.updates)
}

func (s *Server) stampRevision(meta *types.Metadata) {
	s.revision++
	meta.Revision = "rev-" + strconv.Itoa(s.revision)
}

type authService struct {
	proto.UnimplementedAuthServiceServer
	s *Server
}

type usersService struct {
	userspb.UnimplementedUsersServiceServer
	s *Server
}

func (a authService) Ping(context.Context, *proto.PingRequest) (*proto.PingResponse, error) {
	return &proto.PingResponse{ClusterName: clusterName, ServerVersion: serverVersion}, nil
}

func (a authService) ListRoles(_ context.Context, req *proto.ListRolesRequest) (*proto.ListRolesResponse, error) {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()

	names := sortedKeys(a.s.roles)
	page, next := paginate(names, req.StartKey, int(req.Limit))

	resp := &proto.ListRolesResponse{NextKey: next}
	for _, name := range page {
		resp.Roles = append(resp.Roles, a.s.roles[name].Clone().(*types.RoleV6))
	}
	return resp, nil
}

func (a authService) GetRole(_ context.Context, req *proto.GetRoleRequest) (*types.RoleV6, error) {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()

	role, ok := a.s.roles[req.Name]
	if !ok {
		return nil, trail.ToGRPC(trace.NotFound("role %q is not found", req.Name))
	}
	return role.Clone().(*types.RoleV6), nil
}

func (a authService) CreateRole(_ context.Context, req *proto.CreateRoleRequest) (*types.RoleV6, error) {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()

	name := req.Role.GetName()
	if _, ok := a.s.roles[name]; ok {
		return nil, trail.ToGRPC(trace.AlreadyExists("role %q already exists", name))
	}

	role := req.Role.Clone().(*types.RoleV6)
	a.s.stampRevision(&role.Metadata)
	a.s.roles[name] = role
	return role.Clone().(*types.RoleV6), nil
}

func (a authService) DeleteRole(_ context.Context, req *proto.DeleteRoleRequest) (*emptypb.Empty, error) {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()

	if _, ok := a.s.roles[req.Name]; !ok {
		return nil, trail.ToGRPC(trace.NotFound("role %q is not found", req.Name))
	}
	delete(a.s.roles, req.Name)
	return &emptypb.Empty{}, nil
}

func (a authService) CreateResetPasswordToken(_ context.Context, req *proto.CreateResetPasswordTokenRequest) (*types.UserTokenV3, error) {
	a.s.mu.Lock()
	defer a.s.mu.Unlock()

	if _, ok := a.s.users[req.Name]; !ok {
		return nil, trail.ToGRPC(trace.NotFound("user %q is not found", req.Name))
	}

	a.s.revision++
	tokenID := "token-" + strconv.Itoa(a.s.revision)
	return &types.UserTokenV3{
		Kind:     types.KindUserToken,
		Version:  types.V3,
		Metadata: types.Metadata{Name: tokenID},
		Spec: types.UserTokenSpecV3{
			User: req.Name,
			URL:  "https://" + a.s.addr + "/web/invite/" + tokenID,
		},
	}, nil
}

func (u usersService) GetUser(_ context.Context, req *userspb.GetUserRequest) (*userspb.GetUserResponse, error) {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()

	user, ok := u.s.users[req.Name]
	if !ok {
		return nil, trail.ToGRPC(trace.NotFound("user %q is not found", req.Name))
	}
	return &userspb.GetUserResponse{User: user.DeepCopy().(*types.UserV2)}, nil
}

func (u usersService) ListUsers(_ context.Context, req *userspb.ListUsersRequest) (*userspb.ListUsersResponse, error) {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()

	names := sortedKeys(u.s.users)
	page, next := paginate(names, req.PageToken, int(req.PageSize))

	resp := &userspb.ListUsersResponse{NextPageToken: next}
	for _, name := range page {
		resp.Users = append(resp.Users, u.s.users[name].DeepCopy().(*types.UserV2))
	}
	return resp, nil
}

func (u usersService) CreateUser(_ context.Context, req *userspb.CreateUserRequest) (*userspb.CreateUserResponse, error) {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()

	name := req.User.GetName()
	if _, ok := u.s.users[name]; ok {
		return nil, trail.ToGRPC(trace.AlreadyExists("user %q already exists", name))
	}

	user := req.User.DeepCopy().(*types.UserV2)
	u.s.stampRevision(&user.Metadata)
	u.s.users[name] = user
	return &userspb.CreateUserResponse{User: user.DeepCopy().(*types.UserV2)}, nil
}

func (u usersService) UpdateUser(_ context.Context, req *userspb.UpdateUserRequest) (*userspb.UpdateUserResponse, error) {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()

	name := req.User.GetName()
	current, ok := u.s.users[name]
	if !ok {
		return nil, trail.ToGRPC(trace.NotFound("user %q is not found", name))
	}
	if revision := req.User.GetRevision(); revision != "" && revision != current.GetRevision() {
		return nil, trail.ToGRPC(trace.CompareFailed(
			"resource revision does not match, it may have been concurrently created|modified|deleted; " +
				"please work from the latest state, or use --force to overwrite"))
	}

	user := req.User.DeepCopy().(*types.UserV2)
	u.s.stampRevision(&user.Metadata)
	u.s.users[name] = user
	u.s.updates = append(u.s.updates, user.DeepCopy().(*types.UserV2))
	return &userspb.UpdateUserResponse{User: user.DeepCopy().(*types.UserV2)}, nil
}

func (u usersService) DeleteUser(_ context.Context, req *userspb.DeleteUserRequest) (*emptypb.Empty, error) {
	u.s.mu.Lock()
	defer u.s.mu.Unlock()

	if _, ok := u.s.users[req.Name]; !ok {
		return nil, trail.ToGRPC(trace.NotFound("user %q is not found", req.Name))
	}
	delete(u.s.users, req.Name)
	return &emptypb.Empty{}, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func paginate(sorted []string, startKey string, limit int) ([]string, string) {
	if limit <= 0 {
		limit = defaultPage
	}

	start := sort.SearchStrings(sorted, startKey)
	end := start + limit
	if end >= len(sorted) {
		return sorted[start:], ""
	}
	return sorted[start:end], sorted[end]
}
