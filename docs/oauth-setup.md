# OAuth setup for private ChatGPT access

Use this guide when a remote ChatGPT connector must identify **you** before it
can use `codex-remote-exec`. Your MCP service can still be private: HAProxy
exposes one HTTPS endpoint while the application listens only on `127.0.0.1`.

OAuth adds a separate identity provider (also called an authorization server).
It signs an access token after you log in; `codex-remote-exec` checks that token
on every MCP request. HAProxy terminates TLS and forwards requests, but does
not replace the authorization server.

## Before you start

You need:

- A stable public HTTPS URL for the MCP endpoint, such as
  `https://mcp.example.com/mcp`.
- HAProxy forwarding that endpoint to the loopback service.
- An OAuth 2.1/OpenID Connect provider where you can create your own user
  account. This can be a hosted provider or a self-hosted authorization server.
- A provider that publishes discovery metadata, supports authorization-code
  flow with PKCE `S256`, and supports either Client ID Metadata Documents
  (CIMD, preferred), dynamic client registration (DCR), or the ChatGPT client
  registration method your provider documents.

The authorization provider is not another MCP server and does not make your
MCP public. It is the login service that establishes that the user approving a
ChatGPT connection is you.

## The three configuration values

Set these in `.runtime/service.env` after running `./setup.sh`:

```ini
MCP_OAUTH_AUDIENCE=https://mcp.example.com/mcp
MCP_OAUTH_ISSUER=https://login.example-idp.com/
MCP_OAUTH_JWKS_URL=https://login.example-idp.com/.well-known/jwks.json
```

### `MCP_OAUTH_AUDIENCE`

Choose this value yourself. It must be the exact public HTTPS `/mcp` URL that
clients use, and must also be configured as the API/resource identifier at your
authorization provider. The resulting access token must contain this value as
its audience (`aud`) or resource.

### `MCP_OAUTH_ISSUER`

Obtain this exact value from your provider's discovery document. Do not add or
remove a trailing slash; issuer comparisons are exact.

### `MCP_OAUTH_JWKS_URL`

Obtain this from the `jwks_uri` field in your provider's discovery document. It
is a public URL containing the signing keys that this service uses to verify
access tokens.

Most OIDC providers publish discovery at:

```text
https://<provider-host>/.well-known/openid-configuration
```

Look for `issuer` and `jwks_uri` in that JSON response. Some providers instead
use OAuth authorization-server metadata at
`/.well-known/oauth-authorization-server`.

## Configure the authorization provider

The names vary by provider, but configure these concepts:

1. Create your personal user account. Do not create accounts for people who
   should not access this MCP.
2. Create an API, resource server, or protected resource. Its identifier must
   be exactly the value of `MCP_OAUTH_AUDIENCE`, including `/mcp`.
3. Permit authorization-code flow with PKCE and advertise `S256` in provider
   metadata.
4. Enable the `mcp` scope, or change this project's configured scope to one
   your provider issues. The access token must contain the required scope.
5. Configure ChatGPT client registration. CIMD is preferred when available;
   DCR is also supported by ChatGPT. If the provider requires a pre-registered
   client, use the client configuration it documents for ChatGPT.
6. When creating the connector in ChatGPT, copy the exact redirect URI shown in
   its connector settings into the provider's allowed redirect/callback URIs.
   Do not guess it or substitute a generic callback URL.
7. Ensure the provider copies ChatGPT's OAuth `resource` parameter into the
   access token audience/resource claim. It must match
   `MCP_OAUTH_AUDIENCE` exactly.

ChatGPT performs the authorization-code + PKCE exchange. It does not accept a
custom shared API key in place of OAuth for this use case.

## Configure codex-remote-exec

In `.runtime/config.yaml`, enable OAuth and reference the environment values:

```yaml
auth:
  enabled: true
  issuer: "${MCP_OAUTH_ISSUER}"
  audience: "${MCP_OAUTH_AUDIENCE}"
  jwks_url: "${MCP_OAUTH_JWKS_URL}"
  scopes: ["mcp"]
  clock_skew: "30s"
```

In `.runtime/service.env`, add the three
OAuth values:

```ini
MCP_OAUTH_AUDIENCE=https://mcp.example.com/mcp
MCP_OAUTH_ISSUER=https://login.example-idp.com/
MCP_OAUTH_JWKS_URL=https://login.example-idp.com/.well-known/jwks.json
```

Do not put provider client secrets, passwords, or access tokens in either file.
This service needs only public issuer/JWKS information because ChatGPT handles
the login and token exchange.

Install or update the service, then start it:

```sh
./setup.sh
systemctl --user start codex-remote-exec
systemctl --user status codex-remote-exec --no-pager
```

## Add the ChatGPT connector

1. Add your public endpoint, for example `https://mcp.example.com/mcp`, in the
   ChatGPT connector UI.
2. Follow the linking prompt in the browser.
3. Sign in only with the user account you created at the authorization provider.
4. Approve the `mcp` scope.
5. Confirm that tool listing and a harmless read operation work before asking
   the service to modify a repository.

When OAuth is enabled, this service serves protected-resource metadata at
`/.well-known/oauth-protected-resource` and returns an authentication challenge
when a token is absent or invalid. ChatGPT uses those details to find the
provider and start linking.

## Troubleshooting

- **Missing environment variable:** The names in `.runtime/config.yaml` must
  exactly match non-empty entries in `.runtime/service.env` before running
  `setup.sh`.
- **Issuer or audience rejected:** Copy `issuer` exactly from discovery and
  use the exact public HTTPS `/mcp` URL everywhere: provider resource,
  `MCP_OAUTH_AUDIENCE`, and connector endpoint.
- **Token is accepted by the provider but denied by the MCP:** Check that its
  audience/resource equals `MCP_OAUTH_AUDIENCE` and includes the `mcp` scope.
- **ChatGPT never opens a login page:** Check the public protected-resource
  metadata URL, provider discovery URL, PKCE `S256`, and the connector's
  registered redirect URI.
- **JWKS fetch fails:** The service host must be able to reach
  `MCP_OAUTH_JWKS_URL` over HTTPS.

## References

- [OpenAI: Authentication for MCP servers](https://developers.openai.com/plugins/build/auth)
- [MCP authorization specification](https://modelcontextprotocol.io/specification/2025-11-25/basic/authorization)
