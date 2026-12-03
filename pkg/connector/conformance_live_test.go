package connector

import (
	"context"
	"testing"
	"time"

	"github.com/conductorone/baton-sdk/pkg/pagination"
	"github.com/conductorone/baton-sdk/pkg/types/grant"
	"github.com/google/uuid"
	"github.com/gravitational/teleport/api/client/proto"
	apidefaults "github.com/gravitational/teleport/api/defaults"
	"github.com/gravitational/teleport/api/types"
	"github.com/gravitational/teleport/api/types/events"
	"github.com/gravitational/trace"
	"github.com/stretchr/testify/require"

	"github.com/conductorone/baton-teleport/pkg/teleportfake"
)

const (
	eventWaitTimeout = 150 * time.Second
	pageWalkLimit    = 5
	maxEventPages    = 50
)

func probeContext(t *testing.T) context.Context {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func observeCall(t *testing.T, c *teleportfake.Cluster, behavior string, err error) bool {
	t.Helper()

	c.ObserveErr(t, behavior, err)
	if err == nil {
		return true
	}
	if !trace.IsAccessDenied(err) && !trace.IsNotImplemented(err) {
		t.Errorf("%s: unexpected error: %v", behavior, err)
	}
	return false
}

func TestConformanceInventoryReads(t *testing.T) {
	c := teleportfake.NewCluster(t)
	c.RequireLive(t, "the fake does not implement apps, databases or nodes")
	ctx := probeContext(t)

	apps, err := c.Client.GetApps(ctx)
	if observeCall(t, c, "get-apps", err) {
		withName, withRevision := 0, 0
		for _, app := range apps {
			if app.GetName() != "" {
				withName++
			}
			if app.GetMetadata().Revision != "" {
				withRevision++
			}
		}
		c.Observef(t, "get-apps-shape", "count=%d name_present=%d revision_present=%d", len(apps), withName, withRevision)
	}

	dbs, err := c.Client.GetDatabases(ctx)
	if observeCall(t, c, "get-databases", err) {
		withName, withRevision := 0, 0
		for _, db := range dbs {
			if db.GetName() != "" {
				withName++
			}
			if db.GetMetadata().Revision != "" {
				withRevision++
			}
		}
		c.Observef(t, "get-databases-shape", "count=%d name_present=%d revision_present=%d", len(dbs), withName, withRevision)
	}

	all, err := c.Client.GetNodes(ctx, &pagination.Token{})
	if observeCall(t, c, "get-nodes-connector-call", err) {
		hostname, revision, namespace := 0, 0, 0
		for _, wrapper := range all.GetResources() {
			node := wrapper.GetNode()
			if node == nil {
				continue
			}
			if node.GetHostname() != "" {
				hostname++
			}
			if node.GetRevision() != "" {
				revision++
			}
			if node.GetNamespace() == apidefaults.Namespace {
				namespace++
			}
		}
		c.Observef(t, "get-nodes-shape", "count=%d hostname_present=%d revision_present=%d namespace_default=%d next_key_shape=%s",
			len(all.GetResources()), hostname, revision, namespace, teleportfake.KeyShape(all.NextKey))
	}

	startKey := ""
	for page := 1; page <= pageWalkLimit; page++ {
		resp, err := c.Client.GetResources(ctx, &proto.ListResourcesRequest{
			ResourceType: types.KindNode,
			Limit:        1,
			StartKey:     startKey,
		})
		if !observeCall(t, c, "get-nodes-limit-1-call", err) {
			break
		}
		c.Observef(t, "get-nodes-limit-1", "page=%d returned=%d next_key_shape=%s total_count=%d",
			page, len(resp.GetResources()), teleportfake.KeyShape(resp.NextKey), resp.TotalCount)
		startKey = resp.NextKey
		if startKey == "" {
			break
		}
	}

	oversized, err := c.Client.GetResources(ctx, &proto.ListResourcesRequest{ResourceType: types.KindNode, Limit: 100000})
	if observeCall(t, c, "get-nodes-oversized-limit", err) {
		c.Observef(t, "get-nodes-oversized-limit-shape", "returned=%d next_key_shape=%s", len(oversized.GetResources()), teleportfake.KeyShape(oversized.NextKey))
	}
}

func TestConformanceAccessRequests(t *testing.T) {
	c := teleportfake.NewCluster(t)
	c.RequireLive(t, "the fake does not implement access requests")
	ctx := probeContext(t)

	requests, err := c.Client.GetAccessRequests(ctx, types.AccessRequestFilter{})
	if observeCall(t, c, "get-access-requests", err) {
		withUser, withRoles, withState := 0, 0, 0
		for _, request := range requests {
			if request.GetUser() != "" {
				withUser++
			}
			if len(request.GetRoles()) > 0 {
				withRoles++
			}
			if request.GetState().String() != "" {
				withState++
			}
		}
		c.Observef(t, "get-access-requests-shape", "count=%d user_present=%d roles_present=%d state_present=%d", len(requests), withUser, withRoles, withState)
	}

	missing, err := c.Client.GetAccessRequests(ctx, types.AccessRequestFilter{ID: uuid.NewString()})
	if observeCall(t, c, "get-access-requests-unknown-id", err) {
		c.Observef(t, "get-access-requests-unknown-id-shape", "count=%d", len(missing))
	}
}

func TestConformanceCurrentUser(t *testing.T) {
	c := teleportfake.NewCluster(t)
	c.RequireLive(t, "the fake does not implement GetCurrentUser")

	user, err := c.Client.GetCurrentUser(probeContext(t))
	if observeCall(t, c, "get-current-user", err) {
		c.Observef(t, "get-current-user-shape", "name_present=%t matches_identity_cn=%t revision_present=%t roles_count=%d user_type=%s",
			user.GetName() != "", user.GetName() == c.Client.IdentityCommonName(), user.GetMetadata().Revision != "",
			len(user.GetRoles()), user.GetUserType())
	}
}

func TestConformanceLocks(t *testing.T) {
	f := newTestEnv(t)
	f.cluster.RequireLive(t, "the fake does not implement locks")
	c := f.cluster
	ctx := probeContext(t)

	expires := time.Now().Add(time.Hour).UTC()
	lockName, err := c.CreateLock(t, "lock", f.alice, &expires)
	if !observeCall(t, c, "upsert-lock", err) {
		return
	}

	again := types.LockSpecV2{Target: types.LockTarget{User: f.alice}, Message: "second upsert"}
	lock, err := types.NewLock(lockName, again)
	require.NoError(t, err)
	observeCall(t, c, "upsert-lock-existing-name", c.Client.UpsertLock(ctx, lock))

	target := types.LockTarget{User: f.alice}
	filter := &types.LockFilter{Targets: []*types.LockTarget{&target}}
	var locks []types.Lock
	require.Eventually(t, func() bool {
		var listErr error
		locks, _, listErr = c.Client.ListLocks(ctx, 0, "", filter)
		return listErr == nil && len(locks) > 0
	}, 45*time.Second, time.Second)

	var ours, otherTargets, withExpiry int
	for _, l := range locks {
		if l.GetName() == lockName {
			ours++
			if l.LockExpiry() != nil {
				withExpiry++
			}
		}
		if !l.Target().Equals(target) {
			otherTargets++
		}
	}
	c.Observef(t, "list-locks-filtered", "count=%d ours=%d other_targets=%d ours_with_expiry=%d", len(locks), ours, otherTargets, withExpiry)

	page, next, err := c.Client.ListLocks(ctx, 1, "", &types.LockFilter{})
	if observeCall(t, c, "list-locks-limit-1", err) {
		c.Observef(t, "list-locks-limit-1-shape", "returned=%d next_key_shape=%s", len(page), teleportfake.KeyShape(next))
	}

	observeCall(t, c, "delete-lock", c.Client.DeleteLock(ctx, lockName))
	c.ObserveErr(t, "delete-lock-missing", c.Client.DeleteLock(ctx, lockName))
}

func TestConformanceAuditEvents(t *testing.T) {
	from := time.Now().Add(-time.Minute).UTC()
	f := newTestEnv(t)
	f.cluster.RequireLive(t, "the fake does not implement audit events")
	c := f.cluster
	ctx := probeContext(t)

	reviewer := GetRoleResourceForTesting(t, f.reviewer, "")
	auditor := GetRoleResourceForTesting(t, f.auditor, "")
	alice := GetUserResourceForTesting(t, f.alice, "")
	_, _, err := f.roles.Grant(ctx, alice, GetEntitlementForTesting(auditor, f.auditor, roleEntitlement))
	require.NoError(t, err)
	_, err = f.roles.Revoke(ctx, grant.NewGrant(reviewer, roleEntitlement, GetUserResourceForTesting(t, f.bob, "").Id))
	require.NoError(t, err)

	lockName, lockErr := c.CreateLock(t, "lock", f.alice, nil)
	if lockErr == nil {
		require.NoError(t, c.Client.DeleteLock(ctx, lockName))
	}
	observeCall(t, c, "audit-lock-setup", lockErr)

	wanted := map[string]int{"user.create": 2, "user.update": 2, "role.created": 3}
	var found map[string]int
	var all []events.AuditEvent
	var lastKey string
	deadline := time.Now().Add(eventWaitTimeout)
	for polls := 1; ; polls++ {
		var searchErr error
		var pages int
		all, lastKey, pages, searchErr = searchAllEvents(ctx, c, from)
		if !observeCall(t, c, "search-events-resource-changes-call", searchErr) {
			return
		}
		c.Observef(t, "search-events-pages", "pages=%d page_size=%d", pages, eventsPageSize)
		found = map[string]int{}
		for _, e := range all {
			if c.HasPrefix(auditSubject(e)) {
				found[e.GetType()]++
			}
		}
		c.Observef(t, "search-events-poll", "poll=%d window_total=%d prefixed_by_type=%v", polls, len(all), found)
		if eventsFound(found, wanted) || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Second)
	}
	if !eventsFound(found, wanted) {
		t.Errorf("expected prefixed events %v within %s, found %v", wanted, eventWaitTimeout, found)
	}

	ascending := true
	for i := 1; i < len(all); i++ {
		ascending = ascending && !all[i].GetTime().Before(all[i-1].GetTime())
	}
	c.Observef(t, "search-events-resource-changes", "window_total=%d ascending=%t last_key_shape=%s limit=%d prefixed_by_type=%v",
		len(all), ascending, teleportfake.KeyShape(lastKey), eventsPageSize, found)

	for _, e := range all {
		subject := auditSubject(e)
		if !c.HasPrefix(subject) {
			continue
		}
		roles := -1
		switch ev := e.(type) {
		case *events.UserCreate:
			roles = len(ev.Roles)
		case *events.UserUpdate:
			roles = len(ev.Roles)
		}
		c.Observef(t, "audit-event-shape", "type=%s subject=%s id_present=%t time_present=%t code_present=%t roles=%d",
			e.GetType(), subject, e.GetID() != "", !e.GetTime().IsZero(), e.GetCode() != "", roles)
	}

	startKey := ""
	for page := 1; page <= pageWalkLimit; page++ {
		got, next, err := c.Client.SearchEvents(ctx, from, time.Now().UTC(), apidefaults.Namespace,
			resourceChangeEventTypes, 1, types.EventOrderAscending, startKey, "")
		if !observeCall(t, c, "search-events-limit-1-call", err) {
			break
		}
		c.Observef(t, "search-events-limit-1", "page=%d returned=%d next_key_shape=%s", page, len(got), teleportfake.KeyShape(next))
		startKey = next
		if startKey == "" {
			break
		}
	}

	logins, loginKey, err := c.Client.SearchEvents(ctx, from.Add(-24*time.Hour), time.Now().UTC(), apidefaults.Namespace,
		[]string{userLoginEventType}, eventsPageSize, types.EventOrderAscending, "", "")
	if observeCall(t, c, "search-events-user-login", err) {
		ascending := true
		typed := 0
		for i, e := range logins {
			if _, ok := e.(*events.UserLogin); ok {
				typed++
			}
			ascending = ascending && (i == 0 || !e.GetTime().Before(logins[i-1].GetTime()))
		}
		c.Observef(t, "search-events-user-login-shape", "count=%d typed_user_login=%d ascending=%t last_key_shape=%s",
			len(logins), typed, ascending, teleportfake.KeyShape(loginKey))
	}
}

func auditSubject(e events.AuditEvent) string {
	switch ev := e.(type) {
	case *events.UserCreate:
		return ev.Name
	case *events.UserUpdate:
		return ev.Name
	case *events.RoleCreate:
		return ev.Name
	case *events.RoleUpdate:
		return ev.Name
	case *events.LockCreate:
		return ev.Lock.Target.User
	case *events.LockDelete:
		return ev.Lock.Target.User
	}
	return ""
}

func eventsFound(found, wanted map[string]int) bool {
	for typ, n := range wanted {
		if found[typ] < n {
			return false
		}
	}
	return true
}

func searchAllEvents(ctx context.Context, c *teleportfake.Cluster, from time.Time) ([]events.AuditEvent, string, int, error) {
	var all []events.AuditEvent
	firstKey := ""
	startKey := ""
	for pages := 1; pages <= maxEventPages; pages++ {
		page, next, err := c.Client.SearchEvents(ctx, from, time.Now().UTC(), apidefaults.Namespace,
			resourceChangeEventTypes, eventsPageSize, types.EventOrderAscending, startKey, "")
		if err != nil {
			return nil, "", pages, err
		}
		all = append(all, page...)
		if pages == 1 {
			firstKey = next
		}
		if next == "" {
			return all, firstKey, pages, nil
		}
		startKey = next
	}
	return all, firstKey, maxEventPages, nil
}
