package connector

import (
	"context"
	"testing"
	"time"

	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	rs "github.com/conductorone/baton-sdk/pkg/types/resource"
	"github.com/gravitational/trace"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/structpb"
)

func accountInfo(t *testing.T, profile map[string]any) *v2.AccountInfo {
	t.Helper()

	p, err := structpb.NewStruct(profile)
	require.NoError(t, err)
	return &v2.AccountInfo{Profile: p}
}

func TestUserList(t *testing.T) {
	f := newTestEnv(t)

	res, _, err := f.users.List(context.Background(), nil, rs.SyncOpAttrs{})
	require.NoError(t, err)

	byName := map[string]*v2.Resource{}
	for _, r := range res {
		if f.cluster.HasPrefix(r.Id.Resource) {
			byName[r.Id.Resource] = r
		}
	}
	require.Len(t, byName, 2)
	require.Contains(t, byName, f.alice)
	require.Contains(t, byName, f.bob)
	require.Equal(t, v2.Status_RESOURCE_STATUS_ENABLED, rs.GetStatus(byName[f.alice]).GetStatus())
}

func TestUserGet(t *testing.T) {
	f := newTestEnv(t)
	ctx := context.Background()

	res, _, err := f.users.Get(ctx, &v2.ResourceId{ResourceType: userResourceType.Id, Resource: f.alice}, nil)
	require.NoError(t, err)
	require.Equal(t, f.alice, res.Id.Resource)

	_, _, err = f.users.Get(ctx, &v2.ResourceId{ResourceType: userResourceType.Id, Resource: f.cluster.Name("ghost")}, nil)
	require.Error(t, err)
	require.True(t, trace.IsNotFound(err))
}

func TestCreateAccountSeedsLoginsAndRole(t *testing.T) {
	f := newTestEnv(t)
	name := f.cluster.Name("jane-doe")
	f.cluster.TrackUser(t, name)

	resp, secrets, _, err := f.users.CreateAccount(
		context.Background(),
		accountInfo(t, map[string]any{"name": name, "role": f.reviewer}),
		nil,
	)
	require.NoError(t, err)

	success, ok := resp.(*v2.CreateAccountResponse_SuccessResult)
	require.True(t, ok)
	require.Equal(t, name, success.Resource.Id.Resource)

	require.Len(t, secrets, 1)
	require.Equal(t, "password_configuration_link", secrets[0].Name)
	require.NotEmpty(t, secrets[0].Bytes)

	roles, logins := f.userWithRoles(t, name, []string{f.reviewer})
	require.Equal(t, []string{f.reviewer}, roles)
	require.Equal(t, []string{name}, logins)
}

func TestCreateAccountDefaultsToAccessRole(t *testing.T) {
	f := newTestEnv(t)
	f.cluster.RequireFake(t, "the default access role is a built-in cluster role that live tests must not depend on")
	name := f.cluster.Name("jane-doe")
	f.cluster.TrackUser(t, name)

	_, _, _, err := f.users.CreateAccount(context.Background(), accountInfo(t, map[string]any{"name": name}), nil)
	require.NoError(t, err)

	roles, logins := f.userWithRoles(t, name, []string{"access"})
	require.Equal(t, []string{"access"}, roles)
	require.Equal(t, []string{name}, logins)
}

func TestCreateAccountErrors(t *testing.T) {
	f := newTestEnv(t)
	ctx := context.Background()

	t.Run("missing name", func(t *testing.T) {
		_, _, _, err := f.users.CreateAccount(ctx, accountInfo(t, map[string]any{}), nil)
		require.ErrorContains(t, err, "missing required field: name")
	})

	t.Run("user already exists", func(t *testing.T) {
		_, _, _, err := f.users.CreateAccount(ctx, accountInfo(t, map[string]any{"name": f.alice, "role": f.access}), nil)
		require.Error(t, err)
		require.True(t, trace.IsAlreadyExists(err))
	})
}

func TestUserDelete(t *testing.T) {
	f := newTestEnv(t)
	ctx := context.Background()

	_, err := f.users.Delete(ctx, &v2.ResourceId{ResourceType: userResourceType.Id, Resource: f.alice}, nil)
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		_, getErr := f.cluster.Client.GetUser(ctx, f.alice, false)
		return trace.IsNotFound(getErr)
	}, listingVisibilityTimeout, 100*time.Millisecond)

	_, err = f.users.Delete(ctx, &v2.ResourceId{ResourceType: userResourceType.Id, Resource: f.cluster.Name("ghost")}, nil)
	require.Error(t, err)
	require.True(t, trace.IsNotFound(err))
}

func TestUserDeleteRefusesSSOUser(t *testing.T) {
	f := newTestEnv(t)
	server := f.cluster.RequireFake(t, "an SSO user cannot be created through the API")
	name := f.cluster.Name("dave")
	server.AddSSOUser(name, []string{f.access})

	_, err := f.users.Delete(context.Background(), &v2.ResourceId{ResourceType: userResourceType.Id, Resource: name}, nil)
	require.ErrorContains(t, err, "cannot delete federated")
	_, ok := server.User(name)
	require.True(t, ok)
}
