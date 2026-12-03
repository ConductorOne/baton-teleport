package connector

import (
	"context"
	"testing"
	"time"

	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
	"github.com/conductorone/baton-sdk/pkg/types/grant"
	rs "github.com/conductorone/baton-sdk/pkg/types/resource"
	"github.com/gravitational/trace"
	"github.com/stretchr/testify/require"
)

const (
	roleEntitlement          = "member"
	listingVisibilityTimeout = 45 * time.Second
)

func TestRoleList(t *testing.T) {
	f := newTestEnv(t)

	res, _, err := f.roles.List(context.Background(), nil, rs.SyncOpAttrs{})
	require.NoError(t, err)

	var names []string
	for _, r := range res {
		require.Equal(t, roleResourceType.Id, r.Id.ResourceType)
		if !f.cluster.HasPrefix(r.Id.Resource) {
			continue
		}
		names = append(names, r.Id.Resource)

		profile := rs.GetProfile(r).AsMap()
		require.Equal(t, r.Id.Resource, profile["role_name"])
		require.NotEmpty(t, profile["role_id"])
	}
	require.ElementsMatch(t, []string{f.access, f.reviewer, f.auditor}, names)
}

func TestRoleGet(t *testing.T) {
	f := newTestEnv(t)
	ctx := context.Background()

	res, _, err := f.roles.Get(ctx, &v2.ResourceId{ResourceType: roleResourceType.Id, Resource: f.reviewer}, nil)
	require.NoError(t, err)
	require.Equal(t, f.reviewer, res.Id.Resource)
	require.Equal(t, f.reviewer, rs.GetProfile(res).AsMap()["role_name"])

	_, _, err = f.roles.Get(ctx, &v2.ResourceId{ResourceType: roleResourceType.Id, Resource: "missing"}, nil)
	require.Error(t, err)
	require.True(t, trace.IsNotFound(err))
}

func TestRoleGrants(t *testing.T) {
	f := newTestEnv(t)
	ctx := context.Background()

	reviewer := GetRoleResourceForTesting(t, f.reviewer, "")
	grants, _, err := f.roles.Grants(ctx, reviewer, rs.SyncOpAttrs{})
	require.NoError(t, err)
	require.Len(t, grants, 1)
	require.Equal(t, f.bob, grants[0].Principal.Id.Resource)
	require.Equal(t, "role:"+f.reviewer+":"+roleMembership, grants[0].Entitlement.Id)

	access := GetRoleResourceForTesting(t, f.access, "")
	grants, _, err = f.roles.Grants(ctx, access, rs.SyncOpAttrs{})
	require.NoError(t, err)
	require.Len(t, grants, 2)

	auditor := GetRoleResourceForTesting(t, f.auditor, "")
	grants, _, err = f.roles.Grants(ctx, auditor, rs.SyncOpAttrs{})
	require.NoError(t, err)
	require.Empty(t, grants)
}

func TestRoleGrantAddsRoleAndUpdatesLogins(t *testing.T) {
	f := newTestEnv(t)
	ctx := context.Background()

	principal := GetUserResourceForTesting(t, f.alice, "")
	role := GetRoleResourceForTesting(t, f.reviewer, "")
	entitlement := GetEntitlementForTesting(role, f.reviewer, roleEntitlement)

	grants, _, err := f.roles.Grant(ctx, principal, entitlement)
	require.NoError(t, err)
	require.Empty(t, grants)

	roles, logins := f.userWithRoles(t, f.alice, []string{f.access, f.reviewer})
	require.ElementsMatch(t, []string{f.access, f.reviewer}, roles)
	require.Equal(t, expectedLoginsAfterMutation([]string{f.alice}, f.alice), logins)
}

func TestRoleGrantWhenUserHasNoLogins(t *testing.T) {
	f := newTestEnv(t)
	carol := f.cluster.CreateUser(t, "carol", []string{f.access}, nil)

	principal := GetUserResourceForTesting(t, carol, "")
	role := GetRoleResourceForTesting(t, f.reviewer, "")
	entitlement := GetEntitlementForTesting(role, f.reviewer, roleEntitlement)

	_, _, err := f.roles.Grant(context.Background(), principal, entitlement)
	require.NoError(t, err)

	roles, logins := f.userWithRoles(t, carol, []string{f.access, f.reviewer})
	require.ElementsMatch(t, []string{f.access, f.reviewer}, roles)
	require.Equal(t, expectedLoginsAfterMutation(nil, carol), logins)
}

func TestRoleGrantIsIdempotent(t *testing.T) {
	f := newTestEnv(t)
	ctx := context.Background()

	principal := GetUserResourceForTesting(t, f.bob, "")
	role := GetRoleResourceForTesting(t, f.auditor, "")
	entitlement := GetEntitlementForTesting(role, f.auditor, roleEntitlement)

	wantLogins := []string{"root"}
	for range 2 {
		_, _, err := f.roles.Grant(ctx, principal, entitlement)
		require.NoError(t, err)
		wantLogins = expectedLoginsAfterMutation(wantLogins, f.bob)

		roles, logins := f.userWithRoles(t, f.bob, []string{f.access, f.reviewer, f.auditor})
		require.ElementsMatch(t, []string{f.access, f.reviewer, f.auditor}, roles)
		require.Equal(t, wantLogins, logins)
	}
}

func TestRoleGrantAppearsInGrants(t *testing.T) {
	f := newTestEnv(t)
	ctx := context.Background()

	principal := GetUserResourceForTesting(t, f.alice, "")
	role := GetRoleResourceForTesting(t, f.auditor, "")
	entitlement := GetEntitlementForTesting(role, f.auditor, roleEntitlement)

	_, _, err := f.roles.Grant(ctx, principal, entitlement)
	require.NoError(t, err)

	var grants []*v2.Grant
	require.Eventually(t, func() bool {
		f.roles.userCache = nil
		grants, _, err = f.roles.Grants(ctx, role, rs.SyncOpAttrs{})
		return err == nil && len(grants) == 1
	}, listingVisibilityTimeout, time.Second)
	require.Equal(t, f.alice, grants[0].Principal.Id.Resource)
}

func TestRoleGrantErrors(t *testing.T) {
	f := newTestEnv(t)
	ctx := context.Background()
	role := GetRoleResourceForTesting(t, f.reviewer, "")
	entitlement := GetEntitlementForTesting(role, f.reviewer, roleEntitlement)

	t.Run("principal is not a user", func(t *testing.T) {
		_, _, err := f.roles.Grant(ctx, role, entitlement)
		require.ErrorContains(t, err, "only users can be granted role membership")
		f.requireNoUpdates(t)
	})

	t.Run("user not found", func(t *testing.T) {
		principal := GetUserResourceForTesting(t, f.cluster.Name("ghost"), "")
		_, _, err := f.roles.Grant(ctx, principal, entitlement)
		require.Error(t, err)
		require.True(t, trace.IsNotFound(err))
		f.requireNoUpdates(t)
	})
}

func TestRoleRevokeRemovesRoleAndUpdatesLogins(t *testing.T) {
	f := newTestEnv(t)
	ctx := context.Background()

	principal := GetUserResourceForTesting(t, f.bob, "")
	role := GetRoleResourceForTesting(t, f.reviewer, "")

	_, err := f.roles.Revoke(ctx, grant.NewGrant(role, roleEntitlement, principal.Id))
	require.NoError(t, err)

	roles, logins := f.userWithRoles(t, f.bob, []string{f.access})
	require.Equal(t, []string{f.access}, roles)
	require.Equal(t, expectedLoginsAfterMutation([]string{"root"}, f.bob), logins)
}

func TestRoleRevokeRoleUserDoesNotHave(t *testing.T) {
	f := newTestEnv(t)

	principal := GetUserResourceForTesting(t, f.alice, "")
	role := GetRoleResourceForTesting(t, f.auditor, "")

	_, err := f.roles.Revoke(context.Background(), grant.NewGrant(role, roleEntitlement, principal.Id))
	require.NoError(t, err)

	roles, logins := f.userWithRoles(t, f.alice, []string{f.access})
	require.Equal(t, []string{f.access}, roles)
	require.Equal(t, expectedLoginsAfterMutation([]string{f.alice}, f.alice), logins)
}

func TestRoleRevokeErrors(t *testing.T) {
	f := newTestEnv(t)
	ctx := context.Background()
	role := GetRoleResourceForTesting(t, f.reviewer, "")

	t.Run("principal is not a user", func(t *testing.T) {
		_, err := f.roles.Revoke(ctx, grant.NewGrant(role, roleEntitlement, role.Id))
		require.ErrorContains(t, err, "only users can have role membership revoked")
		f.requireNoUpdates(t)
	})

	t.Run("user not found", func(t *testing.T) {
		principal := GetUserResourceForTesting(t, f.cluster.Name("ghost"), "")
		_, err := f.roles.Revoke(ctx, grant.NewGrant(role, roleEntitlement, principal.Id))
		require.Error(t, err)
		require.True(t, trace.IsNotFound(err))
		f.requireNoUpdates(t)
	})
}
