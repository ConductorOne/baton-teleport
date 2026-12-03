package connector

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/conductorone/baton-teleport/pkg/teleportfake"
)

const (
	roleReviewer = "reviewer"
	roleAuditor  = "auditor"
	roleAccess   = "access"
	userAlice    = "alice"
	userBob      = "bob"
)

type fakeCluster struct {
	server *teleportfake.Server
	roles  *roleBuilder
	users  *userBuilder
}

func newFakeCluster(t *testing.T) *fakeCluster {
	t.Helper()

	server := teleportfake.Start(t)
	server.AddRole(roleAccess, "Default access")
	server.AddRole(roleReviewer, "Review access requests")
	server.AddRole(roleAuditor, "Audit sessions")
	server.AddUser(userAlice, []string{roleAccess}, map[string][]string{"logins": {userAlice}})
	server.AddUser(userBob, []string{roleAccess, roleReviewer}, map[string][]string{"logins": {"root"}})

	c := server.NewClient(t)
	return &fakeCluster{
		server: server,
		roles:  newRoleBuilder(c),
		users:  newUserBuilder(c),
	}
}

func (f *fakeCluster) user(t *testing.T, name string) ([]string, []string) {
	t.Helper()

	user, ok := f.server.User(name)
	require.True(t, ok, "user %q must exist", name)
	return user.GetRoles(), user.GetLogins()
}

func expectedLoginsAfterMutation(before []string, username string) []string {
	if slices.Contains(before, username) {
		return slices.Clone(before)
	}
	return append(slices.Clone(before), username)
}
