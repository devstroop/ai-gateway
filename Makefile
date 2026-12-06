.PHONY: build test lint run check-prod check-dev check-stack

# Variables consumed by docker-compose.prod.yml.
# Do NOT export CONFIG_PATH globally — it leaks into `docker compose config`
# and causes relative paths without "./" to be interpreted as named volumes.
# check-prod sets it explicitly with a normalized path.

PROD_COMPOSE_FILE ?= docker-compose.prod.yml
DEV_COMPOSE_FILE ?= docker-compose.yml

# .ONESHELL keeps each recipe in a single shell instance.
# check-prod and check-dev enable strict mode inline via 'set -eu -o pipefail'.
# Other targets (build/test/lint/run) are unaffected since they are single commands.
SHELL := /bin/bash
.ONESHELL:

build:
	go build -o bin/ai-gateway ./cmd/server

test:
	go test ./...

lint:
	golangci-lint run

run:
	go run ./cmd/server

# Pre-flight check for the variables required by docker-compose.prod.yml.
#
#   make check-prod AI_GATEWAY_VERSION=1.2.3 CONFIG_PATH=/path/to/config.toml
#
# Checks that:
#   - AI_GATEWAY_VERSION is set and is a pinned release tag (X.Y.Z[-suffix],
#     without "v" prefix), not a floating tag such as "latest", "main", or a
#     bare "X.Y" minor tag
#   - CONFIG_PATH is set, exists, and is readable. Relative paths are resolved
#     against the compose project directory (the directory containing
#     docker-compose.prod.yml), matching Compose's own resolution.
#     Absolute paths are allowed but must resolve (after symlink resolution)
#     to a path inside the project directory (not the project directory itself).
#   - the image reference can be resolved from the compose file
#   - the image tag exists in the registry (missing tag = hard failure; auth failure = hard failure with login hint)
#   - the config file is valid TOML (fails if tomllib/tomli unavailable)
#
# The image reference is read back from the compose file itself, so this
# always validates exactly the image that would be deployed.
check-prod: check-stack
	set -eu -o pipefail
	command -v python3 >/dev/null 2>&1 || { echo "python3 is required for pre-flight checks"; exit 1; }
	command -v docker >/dev/null 2>&1 || { echo "docker is required for pre-flight checks"; exit 1; }
	docker compose version >/dev/null 2>&1 || { echo "docker compose is required for pre-flight checks"; exit 1; }
	# Use default-value expansion to avoid set -u fatal on unset variables
	test -n "$${AI_GATEWAY_VERSION:-}" || { echo "AI_GATEWAY_VERSION is required (set it to a pinned release tag, e.g. 1.2.3)"; exit 1; }
	# Validate pinned release tag: X.Y.Z[-suffix] (no 'v' prefix, no bare minor tags, no newlines)
	# Suffix must start with alphanumeric and can contain alphanumerics, dots, hyphens
	if ! [[ "$$AI_GATEWAY_VERSION" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z][0-9A-Za-z.-]*)?$$ ]]; then
		echo "AI_GATEWAY_VERSION must be a pinned release tag like 1.2.3 (no 'v' prefix), not a floating tag (got '$$AI_GATEWAY_VERSION')"; exit 1; fi
	test -n "$${CONFIG_PATH:-}" || { echo "CONFIG_PATH is required and must point to a production config file"; exit 1; }
	test -f "$(PROD_COMPOSE_FILE)" || { echo "Compose file not found: $(PROD_COMPOSE_FILE)"; exit 1; }
	PROJECT_DIR=$$(cd "$$(dirname "$(PROD_COMPOSE_FILE)")" && pwd)
	PROJECT_DIR_REAL=$$(python3 -c "import os.path, sys; print(os.path.realpath(sys.argv[1]))" "$$PROJECT_DIR")
	if [ "$${CONFIG_PATH#/}" = "$$CONFIG_PATH" ]; then
		RESOLVED_CONFIG_PATH="$$PROJECT_DIR/$$CONFIG_PATH"
	else
		RESOLVED_CONFIG_PATH="$$CONFIG_PATH"
	fi
	# Resolve symlinks for containment check (all paths must resolve inside project dir, not the project dir itself)
	RESOLVED_CONFIG_PATH_REAL=$$(python3 -c "import os.path, sys; print(os.path.realpath(sys.argv[1]))" "$$RESOLVED_CONFIG_PATH")
	if [ "$${RESOLVED_CONFIG_PATH_REAL#$$PROJECT_DIR_REAL/}" = "$$RESOLVED_CONFIG_PATH_REAL" ] || [ "$$RESOLVED_CONFIG_PATH_REAL" = "$$PROJECT_DIR_REAL" ]; then
		echo "CONFIG_PATH must resolve to a file inside the project directory (after symlink resolution)"; exit 1
	fi
	# Compute normalized relative path for Compose (relative paths only)
	if [ "$${CONFIG_PATH#/}" = "$$CONFIG_PATH" ]; then
		if ! NORM_REL_PATH=$$(python3 -c "import os.path, sys; rp=os.path.relpath(sys.argv[1], sys.argv[2]); print(rp) if rp != '..' and not rp.startswith('../') else sys.exit(1)" "$$RESOLVED_CONFIG_PATH" "$$PROJECT_DIR"); then
			echo "CONFIG_PATH resolves outside project directory"; exit 1
		fi
		COMPOSE_CONFIG_PATH="./$$NORM_REL_PATH"
	else
		COMPOSE_CONFIG_PATH="$$RESOLVED_CONFIG_PATH"
	fi
	test -f "$$RESOLVED_CONFIG_PATH" || { echo "CONFIG_PATH must point to an existing file (got '$$CONFIG_PATH', resolved to '$$RESOLVED_CONFIG_PATH')"; exit 1; }
	test -r "$$RESOLVED_CONFIG_PATH" || { echo "CONFIG_PATH is not readable (got '$$CONFIG_PATH', resolved to '$$RESOLVED_CONFIG_PATH')"; exit 1; }
	# Validate TOML — fail if parser unavailable (tomllib in Python 3.11+, or tomli package)
	if ! python3 -c "import sys; exec('try:\n import tomllib\n tomllib.load(open(sys.argv[1], \"rb\"))\nexcept ImportError:\n  try:\n   import tomli\n   tomli.load(open(sys.argv[1], \"rb\"))\n  except ImportError:\n   sys.exit(2)\nexcept Exception:\n  sys.exit(1)')" "$$RESOLVED_CONFIG_PATH"; then
		rc=$$?
		if [ $$rc -eq 2 ]; then
			echo "error: TOML validation requires Python 3.11+ or 'pip install tomli'"; exit 1
		else
			echo "Config file is not valid TOML: $$RESOLVED_CONFIG_PATH"; exit 1
		fi
	fi
	# Capture compose JSON output separately from stderr
	stderr_file=$$(mktemp)
	trap "rm -f $$stderr_file" EXIT
	if ! OUT=$$(CONFIG_PATH="$$COMPOSE_CONFIG_PATH" AI_GATEWAY_VERSION="$$AI_GATEWAY_VERSION" docker compose -f "$(PROD_COMPOSE_FILE)" config --format json 2> "$$stderr_file"); then
		echo "could not resolve the image reference from $(PROD_COMPOSE_FILE):"
		cat "$$stderr_file" | sed 's/^/  /'
		rm -f "$$stderr_file"
		exit 1
	fi
	rm -f "$$stderr_file"
	# Extract the ai-gateway service image from the parsed JSON (robust and unambiguous)
	if ! IMAGE=$$(echo "$$OUT" | python3 -c "import sys, json; d=json.load(sys.stdin); svc=d.get('services',{}).get('ai-gateway'); print(svc.get('image','')) if svc else sys.exit(1)"); then
		echo "could not resolve the ai-gateway image reference from $(PROD_COMPOSE_FILE)"
		exit 1
	fi
	if [ -z "$$IMAGE" ]; then echo "could not resolve the ai-gateway image reference from $(PROD_COMPOSE_FILE)"; exit 1; fi
	# Capture manifest output and exit code without set -e aborting on failure
	if MANIFEST_OUT=$$(docker manifest inspect "$$IMAGE" 2>&1); then
		MANIFEST_RC=0
	else
		MANIFEST_RC=$$?
	fi
	if [ $$MANIFEST_RC -eq 0 ]; then
		echo "ok: image $$IMAGE exists"
	elif echo "$$MANIFEST_OUT" | grep -qiE "unauthorized|denied|authentication required"; then
		# Auth failure — on private registries (ghcr.io, etc.) this may mean missing login
		# OR a missing image (some registries return 403 for both). Suggest login first.
		echo "error: registry authentication failed for $$IMAGE"
		echo "       If the image tag exists, run 'docker login' for the registry and retry."
		echo "       If the tag does not exist, this error is indistinguishable from auth failure on some registries."
		exit 1
	elif echo "$$MANIFEST_OUT" | grep -qiE "manifest unknown|no such manifest|manifest not found|name unknown|NAME_UNKNOWN|MANIFEST_UNKNOWN"; then
		echo "error: image tag does not exist in registry: $$IMAGE"
		exit 1
	else
		# Any other non-zero exit: warn but don't block (network/architecture/rate-limit etc.)
		echo "warning (best-effort): could not verify image $$IMAGE (network/docker/architecture issue)"
	fi

# Pre-flight check for the dev configuration.
#
#   make check-dev GATEWAY_CONFIG_CONTAINER_PATH=/app/config.toml
#
# Validates that the config file referenced by GATEWAY_CONFIG_CONTAINER_PATH
# exists on the host (under the repo mount). The repo mount target is hard-coded
# to /app (the mount point defined in docker-compose.yml).
# Also validates DEV_MODE is set and non-empty (matching compose guard behavior).
check-dev: check-stack
	set -eu -o pipefail
	command -v python3 >/dev/null 2>&1 || { echo "python3 is required for pre-flight checks"; exit 1; }
	command -v docker >/dev/null 2>&1 || { echo "docker is required for pre-flight checks"; exit 1; }
	docker compose version >/dev/null 2>&1 || { echo "docker compose is required for pre-flight checks"; exit 1; }
	test -f "$(DEV_COMPOSE_FILE)" || { echo "Compose file not found: $(DEV_COMPOSE_FILE)"; exit 1; }
	# Validate DEV_MODE is set and non-empty (matching compose's ${DEV_MODE:?...} guard)
	if [ -z "$${DEV_MODE:-}" ]; then echo "DEV_MODE must be set (e.g., DEV_MODE=1 make check-dev)"; exit 1; fi
	PROJECT_DIR=$$(cd "$$(dirname "$(DEV_COMPOSE_FILE)")" && pwd)
	PROJECT_DIR_REAL=$$(python3 -c "import os.path, sys; print(os.path.realpath(sys.argv[1]))" "$$PROJECT_DIR")
	CONFIG=$${GATEWAY_CONFIG_CONTAINER_PATH:-/app/config.example.toml}
	# Hard-coded mount target from docker-compose.yml (repository mounted at /app)
	MOUNT_TARGET=/app
	if [ "$${CONFIG#$$MOUNT_TARGET/}" = "$$CONFIG" ]; then echo "GATEWAY_CONFIG_CONTAINER_PATH must start with $$MOUNT_TARGET/ (got '$$CONFIG')"; exit 1; fi
	HOST_PATH="$$PROJECT_DIR/$${CONFIG#$$MOUNT_TARGET/}"
	HOST_PATH_REAL=$$(python3 -c "import os.path, sys; print(os.path.realpath(sys.argv[1]))" "$$HOST_PATH")
	if [ "$${HOST_PATH_REAL#$$PROJECT_DIR_REAL/}" = "$$HOST_PATH_REAL" ] || [ "$$HOST_PATH_REAL" = "$$PROJECT_DIR_REAL" ]; then echo "error: resolved config path escapes project directory (got '$$HOST_PATH', realpath '$$HOST_PATH_REAL')"; exit 1; fi
	test -f "$$HOST_PATH" || { echo "Config file not found: $$HOST_PATH (from GATEWAY_CONFIG_CONTAINER_PATH=$$CONFIG)"; exit 1; }
	test -r "$$HOST_PATH" || { echo "Config file not readable: $$HOST_PATH"; exit 1; }
	# Validate TOML — fail if parser unavailable (tomllib in Python 3.11+, or tomli package)
	if ! python3 -c "import sys; exec('try:\n import tomllib\n tomllib.load(open(sys.argv[1], \"rb\"))\nexcept ImportError:\n  try:\n   import tomli\n   tomli.load(open(sys.argv[1], \"rb\"))\n  except ImportError:\n   sys.exit(2)\nexcept Exception:\n  sys.exit(1)')" "$$HOST_PATH"; then
		rc=$$?
		if [ $$rc -eq 2 ]; then
			echo "error: TOML validation requires Python 3.11+ or 'pip install tomli'"; exit 1
		else
			echo "Config file is not valid TOML: $$HOST_PATH"; exit 1
		fi
	fi
	echo "ok: dev config file exists at $$HOST_PATH"

# Validate that stack.env exists and defines the required database variables.
check-stack:
	set -eu -o pipefail; test -f stack.env || { echo "stack.env not found; copy stack.env.example to stack.env"; exit 1; }; command -v python3 >/dev/null 2>&1 || { echo "python3 is required for pre-flight checks"; exit 1; }; python3 -c $$'import sys\npath="stack.env"\nrequired=["GATEWAY_DB_DRIVER","POSTGRES_USER","POSTGRES_PASSWORD","POSTGRES_DB","GATEWAY_DATABASE_URL","LOG_LEVEL"]\nvals={}\nfor line in open(path):\n    s=line.strip()\n    if not s or s.startswith("#"): continue\n    if "=" not in s:\n        print("invalid line in stack.env:", s); sys.exit(1)\n    k,v=s.split("=",1)\n    k=k.strip(); v=v.strip()\n    if len(v)>=2 and v[0] in chr(34)+chr(39) and v[0]==v[-1]:\n        v=v[1:-1]\n    vals[k]=v\nfor k in required:\n    if not vals.get(k):\n        print("missing required stack.env variable:", k); sys.exit(1)\nfrom urllib.parse import urlparse, unquote\nparsed=urlparse(vals["GATEWAY_DATABASE_URL"])\ngot=parsed.password\ngot="" if got is None else got\npw=vals["POSTGRES_PASSWORD"]\nif got != pw and unquote(got) != pw:\n    print("GATEWAY_DATABASE_URL password must match POSTGRES_PASSWORD"); sys.exit(1)\nif (parsed.username or "") != vals["POSTGRES_USER"]:\n    print("GATEWAY_DATABASE_URL username must match POSTGRES_USER"); sys.exit(1)\ndb=parsed.path.lstrip("/")\nif db and db != vals["POSTGRES_DB"]:\n    print("GATEWAY_DATABASE_URL database must match POSTGRES_DB"); sys.exit(1)\nprint("ok: stack.env defines required variables")'
