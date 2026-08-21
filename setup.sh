#!/usr/bin/env bash
# Build and configure a workspace-local codex-remote-exec user service.
set -euo pipefail

readonly SERVICE_NAME="codex-remote-exec"
repo_root=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
runtime_dir="$repo_root/.runtime"
bin_dir="$repo_root/.bin"
db_dir="$repo_root/.db"
log_dir="$repo_root/.log"
projects_dir="$repo_root/.projects"
config_path="$runtime_dir/config.yaml"
env_path="$runtime_dir/service.env"
unit_path="$runtime_dir/$SERVICE_NAME.service"
user_unit_path="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/$SERVICE_NAME.service"

usage() {
  cat <<'EOF'
Usage: ./setup.sh [--config PATH] [--env-file PATH]

Builds and configures a user-level systemd service using only local runtime
files beneath this checkout:
  .bin/       compiled executable
  .db/        SQLite database
  .log/       service log
  .projects/  managed Git repositories
  .runtime/   local configuration, environment file, and rendered unit

All of those directories are ignored by Git. The only file outside the
checkout is a user-systemd symlink pointing back to .runtime/.
EOF
}

fail() { printf 'setup failed: %s\n' "$*" >&2; exit 1; }
require_command() { command -v "$1" >/dev/null 2>&1 || fail "required command not found: $1"; }

config_source=""
env_source=""
created_config=false
needs_initial_configuration=false
config_is_template=false
oauth_issuer=""
oauth_audience=""
oauth_jwks_url=""
while (($#)); do
  case "$1" in
    --config) config_source=${2:?--config requires a path}; shift 2 ;;
    --env-file) env_source=${2:?--env-file requires a path}; shift 2 ;;
    --help|-h) usage; exit 0 ;;
    *) printf 'unknown argument: %s\n' "$1" >&2; usage >&2; exit 2 ;;
  esac
done

require_command go
require_command install
require_command systemctl
require_command sed
require_command cmp

[[ ${EUID} -ne 0 ]] || fail 'run setup.sh as the user who will run the service, not through sudo'

install -d -m 0700 "$runtime_dir" "$bin_dir" "$db_dir" "$log_dir" "$projects_dir"

if [[ -n "$config_source" ]]; then
  [[ -f "$config_source" && -r "$config_source" ]] || fail "configuration file is not readable: $config_source"
  install -m 0600 "$config_source" "$config_path"
elif [[ ! -f "$config_path" ]]; then
  # Preserve connection/authentication choices from the old local location.
  if [[ -f "$repo_root/config.yaml" ]]; then
    install -m 0600 "$repo_root/config.yaml" "$config_path"
  else
    install -m 0600 "$repo_root/config.example.yaml" "$config_path"
    created_config=true
  fi
fi

# A failed first build leaves the copied templates behind. Treat that untouched
# pair as uninitialized on the next run, rather than silently preserving it.
# The second comparison covers templates created before the loopback port moved
# from 8080 to 8000.
if cmp -s "$repo_root/config.example.yaml" "$config_path" ||
  sed 's|listen: "127.0.0.1:8080"|listen: "127.0.0.1:8000"|' "$config_path" |
    cmp -s - "$repo_root/config.example.yaml"; then
  config_is_template=true
fi
if "$created_config"; then
  needs_initial_configuration=true
elif [[ -z "$config_source" && -z "$env_source" && -f "$env_path" ]] &&
  "$config_is_template" &&
  cmp -s "$repo_root/deploy/$SERVICE_NAME.env.example" "$env_path"; then
  needs_initial_configuration=true
fi

# The local deployment always owns its persistent state beneath this checkout,
# even when a caller supplied an older configuration file.
config_tmp=$(mktemp "$runtime_dir/config.yaml.XXXXXX")
sed \
  -e 's|^\([[:space:]]*sqlite_path:[[:space:]]*\).*|\1"${ORCHESTRATOR_WORKSPACE}/.db/orchestrator.db"|' \
  -e 's|^\([[:space:]]*root:[[:space:]]*\).*|\1"${ORCHESTRATOR_WORKSPACE}/.projects"|' \
  "$config_path" > "$config_tmp"
install -m 0600 "$config_tmp" "$config_path"
rm -f "$config_tmp"

prompt_required() {
  local prompt=$1
  local value
  while :; do
    printf '%s: ' "$prompt" > /dev/tty
    read -r value < /dev/tty || fail "unable to read $prompt"
    [[ -n "$value" ]] || { printf '%s cannot be empty.\n' "$prompt" >&2; continue; }
    [[ "$value" != *[[:space:]]* ]] || {
      printf '%s must not contain whitespace.\n' "$prompt" >&2
      continue
    }
    printf '%s' "$value"
    return
  done
}

# Prompt only for an untouched template pair. A supplied or customized
# EnvironmentFile remains caller-owned and is never altered by setup.
if "$needs_initial_configuration" && [[ -r /dev/tty && -w /dev/tty ]]; then
  printf 'Enable OAuth authentication? [y/N] ' > /dev/tty
  read -r enable_auth < /dev/tty || enable_auth=""
  if [[ ${enable_auth,,} == "y" || ${enable_auth,,} == "yes" ]]; then
    oauth_issuer=$(prompt_required 'OAuth issuer')
    oauth_audience=$(prompt_required 'OAuth audience')
    oauth_jwks_url=$(prompt_required 'OAuth JWKS URL')

    config_tmp=$(mktemp "$runtime_dir/config.yaml.XXXXXX")
    sed \
      -e 's|^  enabled: false|  enabled: true|' \
      -e 's|^  # issuer:.*|  issuer: "${MCP_OAUTH_ISSUER}"|' \
      -e 's|^  # audience:.*|  audience: "${MCP_OAUTH_AUDIENCE}"|' \
      -e 's|^  # jwks_url:.*|  jwks_url: "${MCP_OAUTH_JWKS_URL}"|' \
      "$config_path" > "$config_tmp"
    install -m 0600 "$config_tmp" "$config_path"
    rm -f "$config_tmp"
  fi
  config_tmp=$(mktemp "$runtime_dir/config.yaml.XXXXXX")
  sed '1i# Initial configuration completed by setup.sh.' "$config_path" > "$config_tmp"
  install -m 0600 "$config_tmp" "$config_path"
  rm -f "$config_tmp"
elif "$needs_initial_configuration"; then
  printf 'No interactive terminal: using private-mode defaults. Rerun setup.sh from a terminal to configure OAuth.\n' >&2
fi

if [[ -n "$env_source" ]]; then
  [[ -f "$env_source" && -r "$env_source" ]] || fail "environment file is not readable: $env_source"
  install -m 0600 "$env_source" "$env_path"
elif [[ ! -f "$env_path" ]]; then
  install -m 0600 "$repo_root/deploy/$SERVICE_NAME.env.example" "$env_path"
  if [[ -n "$oauth_issuer" ]]; then
    {
      printf 'MCP_OAUTH_ISSUER=%s\n' "$oauth_issuer"
      printf 'MCP_OAUTH_AUDIENCE=%s\n' "$oauth_audience"
      printf 'MCP_OAUTH_JWKS_URL=%s\n' "$oauth_jwks_url"
    } >> "$env_path"
  fi
fi

# Validate only that configuration interpolation has values available to the
# local service. OAuth values are required only when auth.enabled is true.
declare -A service_env=([ORCHESTRATOR_WORKSPACE]="$repo_root")
while IFS= read -r line || [[ -n "$line" ]]; do
  line=${line#"${line%%[![:space:]]*}"}
  [[ -z "$line" || "$line" == \#* || "$line" == \;* ]] && continue
  if [[ "$line" =~ ^([A-Za-z_][A-Za-z0-9_]*)= ]]; then
    variable=${BASH_REMATCH[1]}
    value=${line#*=}
    value=${value#"${value%%[![:space:]]*}"}
    value=${value%"${value##*[![:space:]]}"}
    value=${value#\"}; value=${value%\"}
    value=${value#\'}; value=${value%\'}
    [[ -n "$value" ]] || fail "environment variable $variable in $env_path is empty"
    service_env[$variable]=$value
  else
    fail "invalid EnvironmentFile entry in $env_path: $line"
  fi
done < "$env_path"

auth_enabled=$(awk '
  /^auth:[[:space:]]*($|#)/ { in_auth=1; next }
  in_auth && /^[^[:space:]]/ { in_auth=0 }
  in_auth && /^[[:space:]]*enabled:[[:space:]]*/ {
    sub(/^[[:space:]]*enabled:[[:space:]]*/, ""); sub(/[[:space:]]+#.*$/, ""); print; exit
  }' "$config_path")
config_for_expansion=$(<"$config_path")
if [[ "${auth_enabled,,}" == "false" ]]; then
  config_for_expansion=$(awk '
    /^auth:[[:space:]]*($|#)/ { in_auth=1; next }
    in_auth && /^[^[:space:]]/ { in_auth=0 }
    !in_auth { print }' "$config_path")
fi
mapfile -t config_variables < <(
  printf '%s\n' "$config_for_expansion" | grep -oE '\$\{[A-Za-z_][A-Za-z0-9_]*\}|\$[A-Za-z_][A-Za-z0-9_]*' |
    sed -E 's/^\$\{//; s/\}$//; s/^\$//' | sort -u
)
for variable in "${config_variables[@]}"; do
  [[ -n ${service_env[$variable]+x} ]] || fail "config variable $variable is not defined by $env_path or the local service environment"
done

build_tmp=$(mktemp "$bin_dir/orchestrator.XXXXXX")
trap 'rm -f "$build_tmp"' EXIT
if ! GOTOOLCHAIN=auto go build -o "$build_tmp" "$repo_root/cmd/orchestrator"; then
  fail "Go build failed; see the error above, resolve it, then rerun setup.sh"
fi
install -m 0700 "$build_tmp" "$bin_dir/orchestrator"

escape_sed() { sed 's/[\\&|]/\\&/g' <<<"$1"; }
workspace_escaped=$(escape_sed "$repo_root")
runtime_escaped=$(escape_sed "$runtime_dir")
bin_escaped=$(escape_sed "$bin_dir")
db_escaped=$(escape_sed "$db_dir")
log_escaped=$(escape_sed "$log_dir")
projects_escaped=$(escape_sed "$projects_dir")
unit_tmp=$(mktemp "$runtime_dir/$SERVICE_NAME.service.XXXXXX")
trap 'rm -f "$build_tmp" "$unit_tmp"' EXIT
sed \
  -e "s|@WORKSPACE@|$workspace_escaped|g" \
  -e "s|@RUNTIME_DIR@|$runtime_escaped|g" \
  -e "s|@BIN_DIR@|$bin_escaped|g" \
  -e "s|@DB_DIR@|$db_escaped|g" \
  -e "s|@LOG_DIR@|$log_escaped|g" \
  -e "s|@PROJECTS_DIR@|$projects_escaped|g" \
  "$repo_root/deploy/$SERVICE_NAME.service" > "$unit_tmp"
install -m 0600 "$unit_tmp" "$unit_path"

install -d -m 0700 "$(dirname -- "$user_unit_path")"
ln -sfn "$unit_path" "$user_unit_path"
systemctl --user daemon-reload
systemctl --user enable "$SERVICE_NAME"

printf 'Configured %s from %s\n' "$SERVICE_NAME" "$repo_root"
printf 'Runtime files: %s, %s, %s, %s, %s\n' "$bin_dir" "$db_dir" "$log_dir" "$projects_dir" "$runtime_dir"
printf 'Start it with: systemctl --user start %s\n' "$SERVICE_NAME"
