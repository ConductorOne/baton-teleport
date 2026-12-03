# `baton-teleport` [![Go Reference](https://pkg.go.dev/badge/github.com/conductorone/baton-teleport.svg)](https://pkg.go.dev/github.com/conductorone/baton-teleport) ![ci](https://github.com/conductorone/baton-teleport/actions/workflows/ci.yaml/badge.svg)
`baton-teleport` is a connector for teleport built using the [Baton SDK](https://github.com/conductorone/baton-sdk). It communicates with the teleport API to sync data about users, roles, nodes, apps, and databases.

Check out [Baton](https://github.com/conductorone/baton) to learn more about the project in general.

- [Prerequisites](#prerequisites)
- [Installation](#installation)
   * [Brew](#brew)
   * [Docker](#docker)
   * [Source](#source)
- [Quick Setup ](#quick-setup)
- [On-Prem Setup ](#on-prem-setup)
   * [Run as a service](#run-as-a-service)
- [Local Teleport Instance Setup](#local-teleport-instance-setup)
   * [Alternatively, You can start teleport by generating an invitation token ](#alternatively-you-can-start-teleport-by-generating-an-invitation-token)
- [Contributing, Support, and Issues](#contributing-support-and-issues)
- [`baton-teleport` Command Line Usage](#baton-teleport-command-line-usage)

## Prerequisites
- A running Teleport cluster. For details on how to set this up, see the [Getting Started guide](https://goteleport.com/docs/).
- The tctl admin tool and tsh client tool version >= 15.1.4.
  See [Installation](https://goteleport.com/docs/installation/) for details.
- An identity file named `auth.pem` It can be added, using tctl admin tool.
- Teleport `trial account` sign up for a free teleport Support trial  [developer site](https://goteleport.com/signup/)
- Application Scopes:
  - user
  - role
  - node
  - app
  - db
  -
## Connector capabilities

- Sync Users, roles, nodes, apps and databases.

- Supports entitlements provisioning between users and roles

- Connector actions (usable from a ConductorOne automation "connector action" step):
  - `lock_user`: locks a Teleport user. A lock rejects new requests and terminates active sessions. Arguments: `user` (required, Teleport username), `duration` (optional positive Go duration such as `30m` or `24h`; a bare number is read as seconds; days are not supported; omit for a lock that never expires), `message` (optional, shown to the locked-out user). The user must exist. Each call creates a new lock named `c1-<uuid>`. Repeated calls create separate locks, each with its own expiry. The user stays blocked until the last non-expired lock expires or is removed. The action refuses to lock the connector's own Teleport user (the user the connector authenticates as). It fails closed: if the connector cannot determine its own user, it returns an error and creates no lock. Returns `lock_name` and `expires` (RFC3339, empty if the lock does not expire).
  - `unlock_user`: deletes every non-expired lock whose target is exactly the given user. This applies whatever the lock name or creator is, including locks that people created with `tctl`. Expired locks are ignored. Locks on roles, devices or compound targets (for example user and role) are not deleted. The user does not need to exist. The connector logs the name of each deleted lock. Returns `deleted_locks` (number) and `deleted_lock_names` (list of names).
  - `add_user_login`: adds a login to the `logins` trait of a Teleport user. Arguments: `user` (required, Teleport username) and `login` (required; the connector trims whitespace and rejects an empty value). The connector changes only the `logins` trait. It does not change other traits or roles. If the login is already present, the action succeeds and does not update the user. The user must exist. The action refuses to change the connector's own Teleport user. If another writer changes the user at the same time, the connector reads the user again and retries, up to 3 attempts in total. Returns `user`, `logins` (the list after the action), `applied` (true on every successful call: the `logins` trait is in the requested state) and `changed` (true only if this call updated the user).
  - `remove_user_login`: removes a login from the `logins` trait of a Teleport user. It takes the same arguments and follows the same rules as `add_user_login`. If the login is not present, the action succeeds and does not update the user.
  - Example automation use: run `add_user_login` with `{"user": "jane-doe", "login": "ubuntu"}` to add `ubuntu` to the `logins` trait of the user. A role assigned to the user must also allow the login. Run `remove_user_login` with the same arguments to remove the login from the trait.
  - Teleport grants SSH access through roles. The login actions change only the `logins` trait of the user. The trait allows a login only when a role that the user holds lists logins with a template that references the trait, such as `{{internal.logins}}` or `{{external.logins}}`. A role with fixed logins ignores the trait. To allow a login, a role that is assigned to the user must allow it, either through the trait template or by listing the login directly. The connector does not check the format of a login value. It only trims whitespace and rejects an empty value. The actions need `read` and `update` rights on the `user` resource.
  - User status: the user resource status reflects only the Teleport login lockout (`user.status.is_locked`), which Teleport sets after repeated failed logins. It does not reflect locks that `lock_user` creates, or any other Teleport lock resource. A user that is locked with `lock_user` still syncs as enabled.
  - Locking requires Teleport Enterprise (Identity Governance) and the connector identity needs a role with:
    ```yaml
    rules:
      - resources: [lock]
        verbs: [list, create, read, update, delete]
    ```
    plus read access to `user`. Example arguments: `{"user": "jane-doe", "duration": "24h", "message": "Locked pending investigation"}`.

- Support account provisioning:
  IMPORTANT NOTE: Due to Teleport's security rules, it is not possible to auto-generate and assign passwords to newly created users.
  Therefore, when a new user is created from ConductorOne, a password reset link (associated with a token) will be sent to a vault.
  This allows the user to configure the password for their new account.

# Installation

## Brew

```
brew install conductorone/baton/baton conductorone/baton/baton-teleport
baton-teleport
baton resources
```

## Docker

```
docker run --rm -v $(pwd):/out -e BATON_PROXYADDR=clientProxy public.ecr.aws/conductorone/baton-teleport:latest -f "/out/sync.c1z"
docker run --rm -v $(pwd):/out ghcr.io/conductorone/baton:latest -f "/out/sync.c1z" resources
```

## Source

```
go install github.com/conductorone/baton/cmd/baton@main
go install github.com/conductorone/baton-teleport/cmd/baton-teleport@main

BATON_PROXYADDR=clientProxy baton-teleport
baton resources
```

# Quick Setup
This is the fastest way to get started with `baton-teleport`. However, authentication is temporary and will expire after a short period.
Ideal for quick testing of the connector or for use in short-lived environments.

1. Login
```bash
tsh login --proxy=<cluster_name> --user=<email_account>
```

2. Create auth.pem file
```bash
tctl auth sign --proxy=<cluster_name> --user=<email_account> -o auth.pem
```

3. Run
```bash
baton-teleport --teleport-proxy-address=<cluster_name>:443 --teleport-key-path=auth.pem

# Example
baton-teleport --teleport-proxy-address=conductorone.teleport.sh:443 --teleport-key-path=auth.pem
```

# On-Prem Setup
This setup's token will not expire, but requires more steps.
https://goteleport.com/docs/enroll-resources/machine-id/deployment/linux/

1. Create a bot
```bash
tctl bots add example
```

2. Create the `/etc/tbot.yaml` file
- replace `<your example.teleport.sh:443 >` with your teleport server address
- replace `<your token>` with the token you got from the bot creation

```yaml
version: v2
proxy_server: <your example.teleport.sh:443 >
onboarding:
  join_method: token
  token: <your token>
storage:
  type: directory
  path: /var/lib/teleport/bot
outputs:
  - type: identity
    destination:
      type: directory
      path: /opt/machine-id
```

3. Add roles to the bot
https://goteleport.com/docs/reference/access-controls/roles#preset-roles

```bash
tctl bots update example --add-roles "access,auditor,editor"
```

4. Run the tbot
```bash
tbot -c /etc/tbot.yaml start
```

5. Run the Baton Teleport Connector
   * Replace <your-teleport-server> with your Teleport proxy address (e.g. example.teleport.sh:443).
   * Replace <your-client-id>@<your-instance> with the Client ID provided in the Baton dashboard.
   * Replace <your-client-secret> with the secret token from the Baton dashboard.
   * Replace <path-to-identity> with the same path you configured under outputs.destination.path in /etc/tbot.yaml, followed by /identity.
   ```
   baton-teleport \
   --teleport-proxy-address <your-teleport-server>.teleport.sh:443 \
   --teleport-key-path <path-to-identity>/identity \
   --client-id <your-client-id> \
   --client-secret <your-client-secret> \
   --provisioning
   ```

## Run as a service
You can also set the tbot to run as a service by following the instructions here:
https://goteleport.com/docs/enroll-resources/machine-id/deployment/linux/#create-a-systemd-service

# Local Teleport Instance Setup
Replace `<email_account>` and `<cluster_name>` with your cluster credentials, Also add the port number(:443) to your cluster_name.

1. Install Teleport
```
curl https://goteleport.com/static/install.sh | bash -s 15.1.4
```
2. Adding teleport yaml file
```
sudo teleport configure -o file \
--acme --acme-email=<email_account> \
--cluster-name=<cluster_name>
```
3. Logging your teleport cluster
```
tsh login --proxy=<cluster_name> --user=<email_account>
TELEPORT_CONFIG_FILE="" tctl status
```
4. Start teleport using our teleport yaml file
```
sudo teleport start --config="/etc/teleport.yaml"
```
5. Generate an invitation token with roles for the host.
The invitation token is required for the local computer to join the cluster.
```
TELEPORT_CONFIG_FILE="" tctl tokens add --type=node,app,db
```
  A similar output will be shown:

    teleport start \
    --roles=node \
    `--token=dd5f637d11e94c3fb2ed3516b9482e74` \
    `--ca-pin=sha256:5fc6849caaf45eb70fb564224b727dbce31a32f2a8329910fcebc84aaaee7160` \
    --auth-server=baton-conductorone.teleport.sh:443

6. Open the Teleport configuration file, `/etc/teleport.yaml`,
in an editor on the computer where you installed the Teleport agent and
replace `token` and `ca-pin` with those values you got from the previous step.

7. Stop and Re-start teleport
```
sudo teleport start --config="/etc/teleport.yaml"
```
8. Generating `auth.pem` file using tctl admin tool
```
TELEPORT_CONFIG_FILE="" tctl auth sign --ttl=8h --user=<email_account> --out=auth.pem
```

## Alternatively, You can start teleport by generating an invitation token
1. Generate an invitation token with roles for the host.
```
TELEPORT_CONFIG_FILE="" tctl tokens add --type=node,app,db
```
2. List all valid tokens
```
TELEPORT_CONFIG_FILE="" tctl tokens ls
```
3. Copy the token and assign it to an environment variable on the computer you are enrolling as a resource:
```
export INVITE_TOKEN=<token>
```
4. Start Teleport with the invitation token you saved in the INVITE_TOKEN environment variable:
```
sudo teleport start --token=${INVITE_TOKEN?}
```
5. Generating `auth.pem` file using tctl admin tool
```
TELEPORT_CONFIG_FILE="" tctl auth sign --ttl=8h --user=<email_account> --out=auth.pem
```
# Contributing, Support, and Issues

We started Baton because we were tired of taking screenshots and manually building spreadsheets. We welcome contributions, and ideas, no matter how small -- our goal is to make identity and permissions sprawl less painful for everyone. If you have questions, concerns, or ideas: Please open a Github Issue!

For tests, including the fake Teleport server and the live conformance mode, see [docs/testing.md](docs/testing.md).

See [CONTRIBUTING.md](https://github.com/ConductorOne/baton/blob/main/CONTRIBUTING.md) for more details.

# `baton-teleport` Command Line Usage

```
baton-teleport

Usage:
  baton-teleport [flags]
  baton-teleport [command]

Available Commands:
  capabilities       Get connector capabilities
  completion         Generate the autocompletion script for the specified shell
  help               Help about any command

Flags:
      --client-id string                The client ID used to authenticate with ConductorOne ($BATON_CLIENT_ID)
      --client-secret string            The client secret used to authenticate with ConductorOne ($BATON_CLIENT_SECRET)
  -f, --file string                     The path to the c1z file to sync with ($BATON_FILE) (default "sync.c1z")
  -h, --help                            help for baton-teleport
      --log-format string               The output format for logs: json, console ($BATON_LOG_FORMAT) (default "json")
      --log-level string                The log level: debug, info, warn, error ($BATON_LOG_LEVEL) (default "info")
  -p, --provisioning                    This must be set in order for provisioning actions to be enabled ($BATON_PROVISIONING)
      --skip-full-sync                  This must be set to skip a full sync ($BATON_SKIP_FULL_SYNC)
      --teleport-key-path string        required: Path to the teleport file generated by using the tctl admin tool. Example: "auth.pem". ($BATON_TELEPORT_KEY_PATH)
      --teleport-proxy-address string   required: The fully-qualified teleport proxy service to connect with. Example: "baton.teleport.sh:443". ($BATON_TELEPORT_PROXY_ADDRESS)
      --ticketing                       This must be set to enable ticketing support ($BATON_TICKETING)
  -v, --version                         version for baton-teleport

Use "baton-teleport [command] --help" for more information about a command.
```
