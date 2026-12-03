package connector

import (
	"context"
	"errors"
	"testing"
	"time"

	config "github.com/conductorone/baton-sdk/pb/c1/config/v1"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"

	"github.com/gravitational/teleport/api/types"
	"github.com/gravitational/trace"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

type fakeLoginAPI struct {
	fakeLockAPI
	stored      map[string]types.User
	updateErrs  []error
	updateCalls int
	updatedUser types.User
}

func newFakeLoginAPI(t *testing.T, users ...types.User) *fakeLoginAPI {
	f := &fakeLoginAPI{stored: map[string]types.User{}}
	f.currentUser = "connector-svc"
	for _, u := range users {
		f.stored[u.GetName()] = u
	}
	return f
}

func (f *fakeLoginAPI) GetUser(_ context.Context, name string, _ bool) (types.User, error) {
	f.getCalls++
	if f.getErr != nil {
		return nil, f.getErr
	}
	u, ok := f.stored[name]
	if !ok {
		return nil, trace.NotFound("user %q not found", name)
	}
	return u.Clone(), nil
}

func (f *fakeLoginAPI) UpdateUser(_ context.Context, user types.User) (types.User, error) {
	f.updateCalls++
	if len(f.updateErrs) > 0 {
		err := f.updateErrs[0]
		f.updateErrs = f.updateErrs[1:]
		if err != nil {
			return nil, err
		}
	}
	f.stored[user.GetName()] = user
	f.updatedUser = user
	return user, nil
}

func loginUser(t *testing.T, name string, logins []string, roles []string, other map[string][]string) types.User {
	u, err := types.NewUser(name)
	require.NoError(t, err)
	traits := map[string][]string{}
	for k, v := range other {
		traits[k] = v
	}
	if logins != nil {
		traits["logins"] = logins
	}
	u.SetTraits(traits)
	u.SetRoles(roles)
	return u
}

func runLoginAction(t *testing.T, api lockAPI, add bool, args map[string]any) (*structpb.Struct, error) {
	la := &lockActions{api: api, now: time.Now}
	fn := la.removeUserLogin
	if add {
		fn = la.addUserLogin
	}
	res, _, err := fn(context.Background(), newArgs(t, args))
	return res, err
}

func requireApplied(t *testing.T, res *structpb.Struct) {
	t.Helper()
	require.True(t, res.GetFields()["applied"].GetBoolValue())
}

func resultLogins(t *testing.T, res *structpb.Struct) []string {
	var out []string
	for _, v := range res.GetFields()["logins"].GetListValue().GetValues() {
		out = append(out, v.GetStringValue())
	}
	return out
}

func TestAddUserLogin(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "alice", []string{"root"}, []string{"access"}, nil))
	res, err := runLoginAction(t, api, true, map[string]any{"user": "alice", "login": "  ubuntu "})
	require.NoError(t, err)
	requireApplied(t, res)
	require.Equal(t, 1, api.updateCalls)
	require.Equal(t, []string{"root", "ubuntu"}, api.updatedUser.GetLogins())
	require.Equal(t, "alice", res.GetFields()["user"].GetStringValue())
	require.Equal(t, []string{"root", "ubuntu"}, resultLogins(t, res))
	require.True(t, res.GetFields()["changed"].GetBoolValue())
}

func TestAddUserLoginToUserWithoutLogins(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "alice", nil, nil, nil))
	res, err := runLoginAction(t, api, true, map[string]any{"user": "alice", "login": "root"})
	require.NoError(t, err)
	requireApplied(t, res)
	require.Equal(t, []string{"root"}, resultLogins(t, res))
	require.True(t, res.GetFields()["changed"].GetBoolValue())
}

func TestRemoveUserLogin(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "alice", []string{"root", "ubuntu"}, nil, nil))
	res, err := runLoginAction(t, api, false, map[string]any{"user": "alice", "login": "root"})
	require.NoError(t, err)
	requireApplied(t, res)
	require.Equal(t, 1, api.updateCalls)
	require.Equal(t, []string{"ubuntu"}, api.updatedUser.GetLogins())
	require.Equal(t, []string{"ubuntu"}, resultLogins(t, res))
	require.True(t, res.GetFields()["changed"].GetBoolValue())
}

func TestRemoveLastLogin(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "alice", []string{"root"}, nil, nil))
	res, err := runLoginAction(t, api, false, map[string]any{"user": "alice", "login": "root"})
	require.NoError(t, err)
	requireApplied(t, res)
	require.Empty(t, resultLogins(t, res))
	require.NotNil(t, res.GetFields()["logins"].GetListValue())
	require.Empty(t, api.updatedUser.GetLogins())
}

func TestAddUserLoginAlreadyPresent(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "alice", []string{"root"}, nil, nil))
	res, err := runLoginAction(t, api, true, map[string]any{"user": "alice", "login": "root"})
	require.NoError(t, err)
	requireApplied(t, res)
	require.Zero(t, api.updateCalls)
	require.False(t, res.GetFields()["changed"].GetBoolValue())
	require.Equal(t, []string{"root"}, resultLogins(t, res))
}

func TestRemoveUserLoginAbsent(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "alice", []string{"root"}, nil, nil))
	res, err := runLoginAction(t, api, false, map[string]any{"user": "alice", "login": "ubuntu"})
	require.NoError(t, err)
	requireApplied(t, res)
	require.Zero(t, api.updateCalls)
	require.False(t, res.GetFields()["changed"].GetBoolValue())
	require.Equal(t, []string{"root"}, resultLogins(t, res))
}

func TestRemoveUserLoginAbsentWithNoLogins(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "alice", nil, nil, nil))
	res, err := runLoginAction(t, api, false, map[string]any{"user": "alice", "login": "ubuntu"})
	require.NoError(t, err)
	requireApplied(t, res)
	require.Zero(t, api.updateCalls)
	require.NotNil(t, res.GetFields()["logins"].GetListValue())
	require.Empty(t, resultLogins(t, res))
}

func TestLoginActionsKeepOtherTraitsAndRoles(t *testing.T) {
	other := map[string][]string{"kubernetes_users": {"kube"}, "db_users": {"pg"}}
	for _, add := range []bool{true, false} {
		api := newFakeLoginAPI(t, loginUser(t, "alice", []string{"root"}, []string{"access", "editor"}, other))
		login := "ubuntu"
		if !add {
			login = "root"
		}
		_, err := runLoginAction(t, api, add, map[string]any{"user": "alice", "login": login})
		require.NoError(t, err)
		require.Equal(t, 1, api.updateCalls)
		require.ElementsMatch(t, []string{"access", "editor"}, api.updatedUser.GetRoles())
		traits := api.updatedUser.GetTraits()
		require.Equal(t, []string{"kube"}, traits["kubernetes_users"])
		require.Equal(t, []string{"pg"}, traits["db_users"])
	}
}

func TestLoginActionsUserNotFound(t *testing.T) {
	for _, add := range []bool{true, false} {
		api := newFakeLoginAPI(t)
		_, err := runLoginAction(t, api, add, map[string]any{"user": "ghost", "login": "root"})
		require.ErrorContains(t, err, `user "ghost" not found`)
		require.True(t, trace.IsNotFound(err))
		require.Zero(t, api.updateCalls)
	}
}

func TestLoginActionsRefuseOwnUser(t *testing.T) {
	for _, add := range []bool{true, false} {
		api := newFakeLoginAPI(t, loginUser(t, "connector-svc", []string{"root"}, nil, nil))
		_, err := runLoginAction(t, api, add, map[string]any{"user": "connector-svc", "login": "root"})
		require.ErrorContains(t, err, "connector's own Teleport user")
		require.Zero(t, api.getCalls)
		require.Zero(t, api.updateCalls)
	}
}

func TestLoginActionsCertificateNameRefused(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "cert-svc", nil, nil, nil))
	api.identityCN = "cert-svc"
	_, err := runLoginAction(t, api, true, map[string]any{"user": "cert-svc", "login": "root"})
	require.ErrorContains(t, err, "connector's own Teleport user")
}

func TestLoginActionsInvalidArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    map[string]any
		wantErr string
	}{
		{name: "empty login", args: map[string]any{"user": "alice", "login": ""}, wantErr: "login is required"},
		{name: "whitespace login", args: map[string]any{"user": "alice", "login": "  \t "}, wantErr: "login is required"},
		{name: "missing login", args: map[string]any{"user": "alice"}, wantErr: "login"},
		{name: "missing user", args: map[string]any{"login": "root"}, wantErr: "user"},
		{name: "whitespace user", args: map[string]any{"user": "  ", "login": "root"}, wantErr: "user is required"},
		{name: "no args", args: map[string]any{}, wantErr: "user"},
	}
	for _, tt := range tests {
		for _, add := range []bool{true, false} {
			t.Run(tt.name, func(t *testing.T) {
				api := newFakeLoginAPI(t, loginUser(t, "alice", []string{"root"}, nil, nil))
				_, err := runLoginAction(t, api, add, tt.args)
				require.ErrorContains(t, err, tt.wantErr)
				require.Zero(t, api.getCalls)
				require.Zero(t, api.updateCalls)
			})
		}
	}
}

func TestLoginActionsRetryOnCompareFailed(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "alice", []string{"root"}, nil, nil))
	api.updateErrs = []error{trace.CompareFailed("stale"), trace.CompareFailed("stale")}
	res, err := runLoginAction(t, api, true, map[string]any{"user": "alice", "login": "ubuntu"})
	require.NoError(t, err)
	requireApplied(t, res)
	require.Equal(t, 3, api.updateCalls)
	require.Equal(t, 3, api.getCalls)
	require.True(t, res.GetFields()["changed"].GetBoolValue())
	require.Equal(t, []string{"root", "ubuntu"}, resultLogins(t, res))
}

func TestLoginActionsRetryStopsWhenAlreadyApplied(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "alice", []string{"root"}, nil, nil))
	api.updateErrs = []error{trace.CompareFailed("stale")}
	la := &lockActions{api: &concurrentWriterAPI{fakeLoginAPI: api, login: "ubuntu"}, now: time.Now}
	res, _, err := la.addUserLogin(context.Background(), newArgs(t, map[string]any{"user": "alice", "login": "ubuntu"}))
	require.NoError(t, err)
	requireApplied(t, res)
	require.False(t, res.GetFields()["changed"].GetBoolValue())
	require.Equal(t, 1, api.updateCalls)
}

type concurrentWriterAPI struct {
	*fakeLoginAPI
	login string
}

func (c *concurrentWriterAPI) UpdateUser(ctx context.Context, user types.User) (types.User, error) {
	stored := c.stored[user.GetName()]
	stored.SetLogins(append(stored.GetLogins(), c.login))
	return c.fakeLoginAPI.UpdateUser(ctx, user)
}

func TestLoginActionsCompareFailedExhausted(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "alice", []string{"root"}, nil, nil))
	api.updateErrs = []error{trace.CompareFailed("stale"), trace.CompareFailed("stale"), trace.CompareFailed("stale"), trace.CompareFailed("stale")}
	_, err := runLoginAction(t, api, true, map[string]any{"user": "alice", "login": "ubuntu"})
	require.ErrorContains(t, err, "gave up after 3 attempts")
	require.Equal(t, 3, api.updateCalls)
	require.Equal(t, 3, api.getCalls)
}

func TestLoginActionsOtherUpdateErrorNotRetried(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "alice", []string{"root"}, nil, nil))
	api.updateErrs = []error{errors.New("boom")}
	_, err := runLoginAction(t, api, true, map[string]any{"user": "alice", "login": "ubuntu"})
	require.ErrorContains(t, err, "boom")
	require.Equal(t, 1, api.updateCalls)
	require.Equal(t, 1, api.getCalls)
}

func TestLoginActionsAccessDeniedHint(t *testing.T) {
	api := newFakeLoginAPI(t, loginUser(t, "alice", []string{"root"}, nil, nil))
	api.updateErrs = []error{trace.AccessDenied("nope")}
	_, err := runLoginAction(t, api, true, map[string]any{"user": "alice", "login": "ubuntu"})
	require.ErrorContains(t, err, "resource 'user'")
	require.Equal(t, 1, api.updateCalls)
}

func TestLoginActionsGetUserAccessDeniedHint(t *testing.T) {
	api := newFakeLoginAPI(t)
	api.getErr = trace.AccessDenied("nope")
	_, err := runLoginAction(t, api, true, map[string]any{"user": "alice", "login": "root"})
	require.ErrorContains(t, err, "verbs [read, update]")
	require.NotContains(t, err.Error(), "lock RBAC")
}

func TestLoginActionsCurrentUserAccessDeniedHint(t *testing.T) {
	api := newFakeLoginAPI(t)
	api.currentUserErr = trace.AccessDenied("nope")
	_, err := runLoginAction(t, api, true, map[string]any{"user": "alice", "login": "root"})
	require.ErrorContains(t, err, "verbs [read, update]")
	require.NotContains(t, err.Error(), "lock RBAC")
}

func TestLoginActionsGetUserError(t *testing.T) {
	api := newFakeLoginAPI(t)
	api.getErr = errors.New("unreachable")
	_, err := runLoginAction(t, api, true, map[string]any{"user": "alice", "login": "root"})
	require.ErrorContains(t, err, "failed to get user")
	require.Zero(t, api.updateCalls)
}

func TestLoginSchemas(t *testing.T) {
	for _, schema := range []*v2.BatonActionSchema{addUserLoginSchema(), removeUserLoginSchema()} {
		require.Equal(t, []string{"user", "login"}, schemaFieldNames(schema.GetArguments()))
		require.Equal(t, []string{"user", "logins", "applied", "changed"}, schemaFieldNames(schema.GetReturnTypes()))
		for _, arg := range schema.GetArguments() {
			require.True(t, arg.GetIsRequired(), arg.GetName())
		}
	}
}

func schemaFieldNames(fields []*config.Field) []string {
	names := make([]string, 0, len(fields))
	for _, f := range fields {
		names = append(names, f.GetName())
	}
	return names
}
