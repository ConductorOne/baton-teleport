package connector

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/conductorone/baton-sdk/pkg/actions"
	"github.com/conductorone/baton-sdk/pkg/annotations"
	"github.com/gravitational/trace"
	"google.golang.org/protobuf/types/known/structpb"

	config "github.com/conductorone/baton-sdk/pb/c1/config/v1"
	v2 "github.com/conductorone/baton-sdk/pb/c1/connector/v2"
)

const (
	addUserLoginActionName    = "add_user_login"
	removeUserLoginActionName = "remove_user_login"

	argLogin = "login"

	maxLoginUpdateAttempts = 3
)

func loginArgField() *config.Field {
	return stringArgField(argLogin, "Login", "The login (operating system user name) to add to or remove from the user's logins trait.", "ubuntu", true)
}

func loginReturnTypes() []*config.Field {
	return []*config.Field{
		stringArgField("user", "User", "The Teleport username of the user.", "", false),
		config.Field_builder{
			Name:             "logins",
			DisplayName:      "Logins",
			Description:      "The logins trait of the user after the action.",
			StringSliceField: &config.StringSliceField{},
		}.Build(),
		config.Field_builder{
			Name:        "applied",
			DisplayName: "Applied",
			Description: "True on every successful call. It means the logins trait is in the requested state.",
			BoolField:   &config.BoolField{},
		}.Build(),
		config.Field_builder{
			Name:        "changed",
			DisplayName: "Changed",
			Description: "True only if this call updated the user. False if the logins trait already had the requested state.",
			BoolField:   &config.BoolField{},
		}.Build(),
	}
}

func addUserLoginSchema() *v2.BatonActionSchema {
	return &v2.BatonActionSchema{
		Name:        addUserLoginActionName,
		DisplayName: "Add Teleport user login",
		Description: "Adds a login to the logins trait of a Teleport user. Other traits and roles are not changed. " +
			"If the login is already present, the action succeeds and does not update the user. " +
			"The action refuses to change the connector's own Teleport user.",
		Arguments:   []*config.Field{userArgField(), loginArgField()},
		ReturnTypes: loginReturnTypes(),
	}
}

func removeUserLoginSchema() *v2.BatonActionSchema {
	return &v2.BatonActionSchema{
		Name:        removeUserLoginActionName,
		DisplayName: "Remove Teleport user login",
		Description: "Removes a login from the logins trait of a Teleport user. Other traits and roles are not changed. " +
			"If the login is not present, the action succeeds and does not update the user. " +
			"The action refuses to change the connector's own Teleport user.",
		Arguments:   []*config.Field{userArgField(), loginArgField()},
		ReturnTypes: loginReturnTypes(),
	}
}

func (l *lockActions) addUserLogin(ctx context.Context, args *structpb.Struct) (*structpb.Struct, annotations.Annotations, error) {
	return l.changeUserLogin(ctx, args, true)
}

func (l *lockActions) removeUserLogin(ctx context.Context, args *structpb.Struct) (*structpb.Struct, annotations.Annotations, error) {
	return l.changeUserLogin(ctx, args, false)
}

func (l *lockActions) changeUserLogin(ctx context.Context, args *structpb.Struct, add bool) (*structpb.Struct, annotations.Annotations, error) {
	user, err := l.requireUserArg(args)
	if err != nil {
		return nil, nil, err
	}
	login, err := actions.RequireStringArg(args, argLogin)
	if err != nil {
		return nil, nil, fmt.Errorf("baton-teleport: %w", err)
	}
	login = strings.TrimSpace(login)
	if login == "" {
		return nil, nil, fmt.Errorf("baton-teleport: %s is required", argLogin)
	}
	if err := l.refuseOwnUser(ctx, user, "change logins of", "changing its logins could remove the connector's own access", userRBACHint); err != nil {
		return nil, nil, err
	}

	for attempt := 1; attempt <= maxLoginUpdateAttempts; attempt++ {
		current, err := l.api.GetUser(ctx, user, false)
		if err != nil {
			if trace.IsNotFound(err) {
				return nil, nil, fmt.Errorf("baton-teleport: user %q not found: %w", user, err)
			}
			return nil, nil, wrapAPIErrorWithHint(err, userRBACHint, "failed to get user %q", user)
		}

		logins := slices.Clone(current.GetLogins())
		present := slices.Contains(logins, login)
		if present == add {
			return loginResult(user, logins, false), nil, nil
		}
		if add {
			logins = append(logins, login)
		} else {
			logins = slices.DeleteFunc(logins, func(s string) bool { return s == login })
		}
		current.SetLogins(logins)

		_, err = l.api.UpdateUser(ctx, current)
		switch {
		case err == nil:
			return loginResult(user, logins, true), nil, nil
		case trace.IsCompareFailed(err):
			continue
		default:
			return nil, nil, wrapAPIErrorWithHint(err, userRBACHint, "failed to update user %q", user)
		}
	}
	return nil, nil, fmt.Errorf("baton-teleport: user %q was changed by another writer; gave up after %d attempts, retry the action", user, maxLoginUpdateAttempts)
}

func loginResult(user string, logins []string, changed bool) *structpb.Struct {
	if logins == nil {
		logins = []string{}
	}
	return actions.NewReturnValues(true,
		actions.NewStringReturnField("user", user),
		actions.NewStringListReturnField("logins", logins),
		actions.NewBoolReturnField("applied", true),
		actions.NewBoolReturnField("changed", changed),
	)
}
