package connector

import (
	"context"
	"testing"

	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/types/grant"
	rs "github.com/conductorone/baton-sdk/pkg/types/resource"
	"github.com/gravitational/trace"
	"github.com/stretchr/testify/require"
)

const roleEntitlement = "member"

func TestRoleList(t *testing.T) {
	f := newFakeCluster(t)

	res, _, err := f.roles.List(context.Background(), nil, rs.SyncOpAttrs{})
	require.NoError(t, err)

	names := make([]string, 0, len(res))
	for _, r := range res {
		require.Equal(t, roleResourceType.Id, r.Id.ResourceType)
		names = append(names, r.Id.Resource)
	}
	require.ElementsMatch(t, []string{roleAccess, roleReviewer, roleAuditor}, names)

	profile := rs.GetProfile(res[0]).AsMap()
	require.NotEmpty(t, profile["role_name"])
	require.NotEmpty(t, profile["role_id"])
}

func TestRoleGet(t *testing.T) {
	f := newFakeCluster(t)
	ctx := context.Background()

	res, _, err := f.roles.Get(ctx, &v2.ResourceId{ResourceType: roleResourceType.Id, Resource: roleReviewer}, nil)
	require.NoError(t, err)
	require.Equal(t, roleReviewer, res.Id.Resource)
	require.Equal(t, "Review access requests", rs.GetProfile(res).AsMap()["role_description"])

	_, _, err = f.roles.Get(ctx, &v2.ResourceId{ResourceType: roleResourceType.Id, Resource: "missing"}, nil)
	require.Error(t, err)
	require.True(t, trace.IsNotFound(err))
}

func TestRoleGrants(t *testing.T) {
	f := newFakeCluster(t)
	ctx := context.Background()

	reviewer := GetRoleResourceForTesting(t, roleReviewer, "")
	grants, _, err := f.roles.Grants(ctx, reviewer, rs.SyncOpAttrs{})
	require.NoError(t, err)
	require.Len(t, grants, 1)
	require.Equal(t, userBob, grants[0].Principal.Id.Resource)
	require.Equal(t, "role:"+roleReviewer+":"+roleMembership, grants[0].Entitlement.Id)

	access := GetRoleResourceForTesting(t, roleAccess, "")
	grants, _, err = f.roles.Grants(ctx, access, rs.SyncOpAttrs{})
	require.NoError(t, err)
	require.Len(t, grants, 2)

	auditor := GetRoleResourceForTesting(t, roleAuditor, "")
	grants, _, err = f.roles.Grants(ctx, auditor, rs.SyncOpAttrs{})
	require.NoError(t, err)
	require.Empty(t, grants)
}

func TestRoleGrantAddsRoleAndUpdatesLogins(t *testing.T) {
	f := newFakeCluster(t)
	ctx := context.Background()

	principal := GetUserResourceForTesting(t, userAlice, "")
	role := GetRoleResourceForTesting(t, roleReviewer, "")
	entitlement := GetEntitlementForTesting(role, roleReviewer, roleEntitlement)

	grants, _, err := f.roles.Grant(ctx, principal, entitlement)
	require.NoError(t, err)
	require.Empty(t, grants)

	roles, logins := f.user(t, userAlice)
	require.ElementsMatch(t, []string{roleAccess, roleReviewer}, roles)
	require.Equal(t, expectedLoginsAfterMutation([]string{userAlice}, userAlice), logins)
}

func TestRoleGrantWhenUserHasNoLogins(t *testing.T) {
	f := newFakeCluster(t)
	f.server.AddUser("carol", []string{roleAccess}, nil)

	principal := GetUserResourceForTesting(t, "carol", "")
	role := GetRoleResourceForTesting(t, roleReviewer, "")
	entitlement := GetEntitlementForTesting(role, roleReviewer, roleEntitlement)

	_, _, err := f.roles.Grant(context.Background(), principal, entitlement)
	require.NoError(t, err)

	roles, logins := f.user(t, "carol")
	require.ElementsMatch(t, []string{roleAccess, roleReviewer}, roles)
	require.Equal(t, expectedLoginsAfterMutation(nil, "carol"), logins)
}

func TestRoleGrantIsIdempotent(t *testing.T) {
	f := newFakeCluster(t)
	ctx := context.Background()

	principal := GetUserResourceForTesting(t, userBob, "")
	role := GetRoleResourceForTesting(t, roleAuditor, "")
	entitlement := GetEntitlementForTesting(role, roleAuditor, roleEntitlement)

	wantLogins := []string{"root"}
	for range 2 {
		_, _, err := f.roles.Grant(ctx, principal, entitlement)
		require.NoError(t, err)
		wantLogins = expectedLoginsAfterMutation(wantLogins, userBob)

		roles, logins := f.user(t, userBob)
		require.ElementsMatch(t, []string{roleAccess, roleReviewer, roleAuditor}, roles)
		require.Equal(t, wantLogins, logins)
	}
}

func TestRoleGrantAppearsInGrants(t *testing.T) {
	f := newFakeCluster(t)
	ctx := context.Background()

	principal := GetUserResourceForTesting(t, userAlice, "")
	role := GetRoleResourceForTesting(t, roleAuditor, "")
	entitlement := GetEntitlementForTesting(role, roleAuditor, roleEntitlement)

	_, _, err := f.roles.Grant(ctx, principal, entitlement)
	require.NoError(t, err)

	f.roles.userCache = nil
	grants, _, err := f.roles.Grants(ctx, role, rs.SyncOpAttrs{})
	require.NoError(t, err)
	require.Len(t, grants, 1)
	require.Equal(t, userAlice, grants[0].Principal.Id.Resource)
}

func TestRoleGrantErrors(t *testing.T) {
	f := newFakeCluster(t)
	ctx := context.Background()
	role := GetRoleResourceForTesting(t, roleReviewer, "")
	entitlement := GetEntitlementForTesting(role, roleReviewer, roleEntitlement)

	t.Run("principal is not a user", func(t *testing.T) {
		_, _, err := f.roles.Grant(ctx, role, entitlement)
		require.ErrorContains(t, err, "only users can be granted role membership")
		require.Zero(t, f.server.UpdateCalls())
	})

	t.Run("user not found", func(t *testing.T) {
		principal := GetUserResourceForTesting(t, "ghost", "")
		_, _, err := f.roles.Grant(ctx, principal, entitlement)
		require.Error(t, err)
		require.True(t, trace.IsNotFound(err))
		require.Zero(t, f.server.UpdateCalls())
	})
}

func TestRoleRevokeRemovesRoleAndUpdatesLogins(t *testing.T) {
	f := newFakeCluster(t)
	ctx := context.Background()

	principal := GetUserResourceForTesting(t, userBob, "")
	role := GetRoleResourceForTesting(t, roleReviewer, "")

	_, err := f.roles.Revoke(ctx, grant.NewGrant(role, roleEntitlement, principal.Id))
	require.NoError(t, err)

	roles, logins := f.user(t, userBob)
	require.Equal(t, []string{roleAccess}, roles)
	require.Equal(t, expectedLoginsAfterMutation([]string{"root"}, userBob), logins)
}

func TestRoleRevokeRoleUserDoesNotHave(t *testing.T) {
	f := newFakeCluster(t)

	principal := GetUserResourceForTesting(t, userAlice, "")
	role := GetRoleResourceForTesting(t, roleAuditor, "")

	_, err := f.roles.Revoke(context.Background(), grant.NewGrant(role, roleEntitlement, principal.Id))
	require.NoError(t, err)

	roles, logins := f.user(t, userAlice)
	require.Equal(t, []string{roleAccess}, roles)
	require.Equal(t, expectedLoginsAfterMutation([]string{userAlice}, userAlice), logins)
}

func TestRoleRevokeErrors(t *testing.T) {
	f := newFakeCluster(t)
	ctx := context.Background()
	role := GetRoleResourceForTesting(t, roleReviewer, "")

	t.Run("principal is not a user", func(t *testing.T) {
		_, err := f.roles.Revoke(ctx, grant.NewGrant(role, roleEntitlement, role.Id))
		require.ErrorContains(t, err, "only users can have role membership revoked")
		require.Zero(t, f.server.UpdateCalls())
	})

	t.Run("user not found", func(t *testing.T) {
		principal := GetUserResourceForTesting(t, "ghost", "")
		_, err := f.roles.Revoke(ctx, grant.NewGrant(role, roleEntitlement, principal.Id))
		require.Error(t, err)
		require.True(t, trace.IsNotFound(err))
		require.Zero(t, f.server.UpdateCalls())
	})
}
