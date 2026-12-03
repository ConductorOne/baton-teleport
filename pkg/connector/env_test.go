package connector

import (
	"slices"
	"testing"

	"github.com/gravitational/teleport/api/types"
	"github.com/stretchr/testify/require"

	"github.com/conductorone/baton-teleport/pkg/teleportfake"
)

type testEnv struct {
	cluster *teleportfake.Cluster
	roles   *roleBuilder
	users   *userBuilder

	access   string
	reviewer string
	auditor  string
	alice    string
	bob      string
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()

	c := teleportfake.NewCluster(t)
	e := &testEnv{
		cluster:  c,
		roles:    newRoleBuilder(c.Client),
		users:    newUserBuilder(c.Client),
		access:   c.CreateRole(t, "access", types.RoleSpecV6{}),
		reviewer: c.CreateRole(t, "reviewer", types.RoleSpecV6{}),
		auditor:  c.CreateRole(t, "auditor", types.RoleSpecV6{}),
	}
	e.alice = c.CreateUser(t, "alice", []string{e.access}, map[string][]string{"logins": {c.Name("alice")}})
	e.bob = c.CreateUser(t, "bob", []string{e.access, e.reviewer}, map[string][]string{"logins": {"root"}})
	c.AwaitListed(t, []string{e.alice, e.bob}, []string{e.access, e.reviewer, e.auditor})

	return e
}

func (e *testEnv) user(t *testing.T, name string) ([]string, []string) {
	t.Helper()

	user, err := e.cluster.Client.GetUser(t.Context(), name, false)
	require.NoError(t, err)
	return user.GetRoles(), user.GetLogins()
}

func (e *testEnv) requireNoUpdates(t *testing.T) {
	t.Helper()

	if e.cluster.Fake != nil {
		require.Zero(t, e.cluster.Fake.UpdateCalls())
	}
}

func expectedLoginsAfterMutation(before []string, username string) []string {
	if slices.Contains(before, username) {
		return slices.Clone(before)
	}
	return append(slices.Clone(before), username)
}
