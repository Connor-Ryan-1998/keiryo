# keiryō reference

Detailed configuration, operation and protocol reference. Start with the
[README](https://github.com/Connor-Ryan-1998/keiryo/blob/main/README.md#quickstart-docker-compose) for installation and
[CONTRIBUTING](https://github.com/Connor-Ryan-1998/keiryo/blob/main/CONTRIBUTING.md#local-preview) for the temporary local preview.
All commands below run from the repository root, not the `docs/` directory.

## Preview and troubleshooting

Preview runs a real local hub and agent, not synthetic fleet data. It binds both
listeners to `127.0.0.1`; the printed `Preview data:` directory holds private
configuration, credentials and history. Do not share it or expose preview through
a public tunnel. Bootstrap passwords require 6–72 bytes and punctuation or a symbol.

Docker socket selection uses `DOCKER_CONTEXT`, then `DOCKER_HOST`, then the current
Docker context, with a local socket fallback if the CLI is unavailable. Only Unix
sockets are supported; SSH/TCP contexts fail rather than accessing a remote daemon.

```sh
docker context show
docker context inspect
```

On macOS, host metrics describe macOS while Docker Desktop containers run in a Linux
VM. Their resource totals can differ. Preview excludes the virtual `devfs`
filesystem; manual configuration needs that exclusion and the correct Docker socket.

| Symptom | Action |
| --- | --- |
| Command not found | Install the README prerequisites and check `PATH`; some systems name Go Task `go-task`. |
| Missing uv project/lockfile | Run `uv sync --locked` from the application root. |
| Browser cannot connect | Keep preview running and use the current printed URL; each run chooses new ports. |
| Missing CPU/rates | Wait about one minute for the second observation; gaps never mean zero. |
| No containers | Start Docker, inspect the selected context/socket and check permissions. Host metrics work without Docker. |
| SSH/TCP context rejected | Select a local Unix-socket context. Never expose the Docker API or make its socket world-writable. |
| Old UI/icon | Stop and rerun preview to rebuild embedded assets, open the new URL, then hard-refresh. |
| Lost password/history | Expected after Ctrl+C; use persistent setup below to retain data. |

## Persistent local setup

Use this instead of the temporary preview when you want fixed ports, custom JSON configuration or history that survives a restart. From the repository root, build the native binary and create the example token **once**:

```sh
uv run --locked task build TARGET=native
(umask 077; set -C; openssl rand -hex 32 > examples/node-1.token)
bin/monitoring hub -config examples/hub.json
```

The token command refuses to overwrite an existing file; keep the existing token on subsequent runs. Open `http://127.0.0.1:9080`, sign in with **admin / admin**, and set a private password. The example stores SQLite data in `data/monitoring.db`; a normal restart preserves the password and history. Keep initial setup private: another person who can reach bootstrap can claim the default account first. All sessions are revoked after a password change.

In a second terminal on the same Linux host, run the agent with the corresponding config/token:

```sh
bin/monitoring agent -config examples/agent.json
```

Stop each process with **Ctrl+C**. To load source changes, stop both, rebuild and restart; to change JSON configuration, restart the affected process. Do not delete the database to update the UI. On macOS, prefer the interactive preview for automatic Docker Desktop socket selection and the `devfs` exclusion; manual configuration needs those adjustments explicitly.

For other hosts, copy `examples/agent.json` and adjust its stable `host_id`, display name, hub URL and credential path. Give each host its **own** random token; add the same token's file path to the hub's `agents` mapping. Files must be regular files with permissions `0600` or stricter, containing at least 32 non-whitespace characters. Tokens/configuration are not compiled into the executable. Never commit real tokens, local configuration or databases.

The example agent URL is loopback for development. Remote HTTP ingestion is only appropriate over a private encrypted overlay; use HTTPS on other networks. There is no built-in TLS server or automatic agent registration.

## Configuration

JSON files override defaults; restart to apply. Unknown keys, multiple JSON values and invalid limits fail startup. Relative database/socket/credential paths resolve against the JSON file's directory. Do not put secrets in JSON examples.

### Hub fields

| Field | Default / meaning |
| --- | --- |
| `ui_listen` | `127.0.0.1:9080` |
| `agent_listen` | `127.0.0.1:9081`; separate private listener |
| `database` | `monitoring.db` |
| `auth_mode` | `local` or explicit `proxy`; never automatic fallback |
| `public_url` | `http://127.0.0.1:9080`; HTTPS except numeric loopback development |
| `trusted_proxies` | Empty; required for proxy mode, CIDR strings |
| `agents` | Host ID → credential-file path |
| `raw_hours` | `24` |
| `bucket_seconds` | `300`; grid is recorded in the database |
| `summary_days` | `30` |
| `stale_seconds`, `offline_seconds` | `180`, `300` since accepted contact |
| `disk_health_mountpoints` | `[]` (all mounts); exact clean absolute mountpoints for disk health, alerts and the fleet storage table, e.g. `["/"]`. Collection and detailed host charts are unchanged. |
| `alert_policy` | Resource thresholds and container severity/lifecycle policy; see below. Omitted fields retain defaults. |
| `discord_webhook_file` | Empty (disabled); optional restricted file containing an HTTPS Discord webhook URL. Applies to every alert category. |
| `alert_pending_seconds` | `120`; condition transitions must persist this long before notification, including recovery. Range `0`–`86400`. |
| `backup_jobs` | Empty; expected `{host, job, max_age_seconds}` entries. Hosts must be configured agents; job IDs must be unique per host. |
| `http_checks` | Empty; hub-side HTTP(S) probes. See [HTTP checks](#http-checks). |
| `expected_containers` | Empty; `{host, name, severity}` containers that must exist. See [expected containers](#expected-containers). |
| `heartbeat_url_file`, `heartbeat_seconds` | Empty (disabled), `60`; restricted file with an HTTPS push URL pinged while the hub is healthy. See [hub health](#hub-health-heartbeat-and-self-metrics). |
| `metrics_token_file` | Empty (disabled); restricted bearer token for `GET /metrics` on the agent listener. Must differ from every agent token. |
| `future_seconds` | `300`; maximum future sample clock skew |
| `max_body_bytes` | `2097152`; agent request limit |
| `max_entities` | `2048` metrics/containers per sample |
| `max_requests` | `32` concurrent requests per UI/API boundary |
| `log_lines`, `log_bytes` | `200`, `262144` per snapshot |
| `log_timeout_seconds`, `log_queue` | `15`, `32`; one pending request per host |
| `log_query_timeout_seconds` | `45` (1–60); used for Logs tab fetches with a lookback or filter conditions |
| `log_presets` | Logs tab presets; omitted means the defaults below. `[]` disables all presets except **Container · raw** |

Changing retention is supported. Changing the summary bucket grid requires a new database rather than silently mixing incompatible summaries. Existing sessions and login state live in SQLite; deleting the database destroys them and the metrics history.

### Alert policy

The hub receives observations from agents and evaluates a policy supplied through its JSON configuration. No service names or deployment-specific exceptions are built into the application. The same conditions control dashboard health and optional Discord notifications: contact/measurement availability, CPU, memory, disk, containers, collection errors and expected backups.

### Discord notifications

Set `discord_webhook_file` to a separate regular file, mode `0600` or stricter. Its contents must be an HTTPS `discord.com/api/webhooks/...` or `discordapp.com/api/webhooks/...` URL without query parameters. Relative paths resolve against the hub configuration directory. The hub validates the secret at startup and rereads it for delivery; never put the URL into examples, telemetry, browser configuration or logs. Omit the setting to disable notifications without disabling dashboard conditions.

The background worker evaluates configured hosts and HTTP checks every 30 seconds, even without a browser or Discord. A condition must persist for `alert_pending_seconds` (default 120) before activation, severity-change or recovery delivery. The dashboard uses the same timing: a new warning/critical condition shows as **pending** (dashed amber pill, for example `critical if it lasts 2m (40s so far)`) and does not change host health or the fleet summary until it has lasted the pending period. A spike that clears restarts the period. While a condition escalates (warning to critical), the dashboard keeps the confirmed warning until critical is sustained. Set `alert_pending_seconds` to `0` to show breaches immediately. Changing a reading's numeric value does not resend an unchanged severity. Container names provide identity across replacement; missing containers and missing measurements do not prove recovery. A fresh complete state snapshot can clear collection errors. State and retry deadlines persist in SQLite. Restarting the hub does not resend acknowledged alerts. Notifications suppress Discord mentions and bound message size.

Requests time out after eight seconds. Temporary failures back off from 30 seconds to one hour; rate limits honor `Retry-After`, with a shared persistent webhook cooldown. Permanent HTTP rejections retry hourly so a repaired webhook can recover. Delivery is at-least-once: a crash after Discord accepts a message but before SQLite records its acknowledgement can duplicate that message. Conditions that clear before any activation is delivered do not send a recovery-only notification. A continuously unavailable webhook can coalesce intermediate state changes into the latest condition.

The hub cannot report its own complete outage. Use an independent watchdog for that. Cold backup downtime can postpone delivery until the hub restarts; the pending period filters short interruptions but is not a scheduled maintenance window.

### Expected backup jobs

Configure `backup_jobs`, for example `[{"host":"node-1","job":"daily","max_age_seconds":108000}]`, and the corresponding agent file below. The example allows 30 hours between successful daily backups. A failed last run is critical immediately after the pending period; no successful run within the deadline is also critical. Missing, invalid or stale status is unavailable, never healthy. Running jobs retain their previous success time and become overdue when that success passes the deadline. Healthy jobs and last success times remain visible on **Alerts & Hosts**. Success means the backup command, retention and application restart finished, not that an isolated restore passed.

Example hub configuration fragment (replace the example host/container names):

```json
{
  "alert_policy": {
    "resources": {
      "cpu": {"warning": 80, "critical": 95},
      "memory": {"warning": 80, "critical": 90},
      "disk": {"warning": 80, "critical": 90}
    },
    "containers": {
      "stopped": "warning",
      "unhealthy": "critical",
      "starting": "warning"
    },
    "container_overrides": [
      {"host": "node-1", "name": "database-migration", "lifecycle": "oneshot", "failure": "critical"}
    ]
  }
}
```

- **Defaults:** each resource warns at **≥80%** and becomes critical at **≥90%**. All three container severities default to `warning`. Partial configuration retains unspecified defaults, including individual thresholds. Resources require finite `0 <= warning < critical <= 100`; severity values must be `warning` or `critical`. Unknown fields and invalid rules fail startup.
- **Restart loops:** `containers.restart_loop` (default `{"restarts":3,"window_seconds":600,"severity":"warning"}`) flags a container whose Docker restart count rose by at least `restarts` within the window, for example `worker restarted 4× in 10m`. It compares the current count with the earliest stored container snapshot inside the window, by container ID: containers created inside the window count from zero and recreated containers start over. Only fresh state is judged. `restarts: 0` disables it. The window must fit within `raw_hours`. A `container_overrides` entry may set `restart_loop` for one container (lifecycle is then optional); a zero window or empty severity inherits the global rule, and `restarts: 0` disables it for that container. The condition clears once the window no longer contains enough restarts.
- **Disk forecast:** `resources.disk.forecast` (default `{"days":7,"window_hours":72,"severity":"warning"}`) fits a least-squares line to each disk-health mount's used bytes (summary buckets over `window_hours`) and raises `Disk forecast` when that line reaches capacity within `days`, for example `/ full in about 3.0 days at 10.0 GiB/day`. It needs at least 24 hours of history and a fresh host; flat or shrinking usage is healthy. It respects `disk_health_mountpoints`. `days: 0` disables it; `window_hours` is 24–8760 and must fit within `summary_days`. A linear trend cannot predict sudden bulk writes.
- **Container rules:** `stopped` applies to any state other than `running`; running containers use `unhealthy` or `starting` when Docker reports that health status. Running containers without a health check have no container condition. Collection errors remain warnings; missing/stale readings remain unavailable independently of policy.
- **One-shot precedence:** an override matches an exact stable **host ID**, not its display name, and exact container name (without Docker's leading `/`). Both are required; duplicate host/name rules are rejected, and at most 2,048 rules are allowed. Only `oneshot` lifecycle is supported. A matching `exited` container with a known exit code of **0** is healthy; a nonzero exit uses `failure`, which defaults to the configured `stopped` severity. The override does not suppress unhealthy running containers, unstarted jobs, or unknown exit codes. Other hosts/containers use the global rules. An absent/deleted container is not detected as a missing expected service.
- **Observations stay intact:** policy changes do not delete containers, change application data, or rewrite stored history. Charts use the current policy, including for historical readings. Exit codes are optional observations; old samples and failed/missing inspection fields remain unknown, never assumed successful.
- **Upgrade hub first, then agents.** Older hubs reject the new `exit_code` sample field. The upgraded hub accepts older agents and existing SQLite data without a migration; one-shot successes remain warnings until an upgraded agent supplies a known successful exit code. Restart the hub to apply policy changes; there is no live reload. For rollback, downgrade agents before the hub and remove unsupported configuration fields.

### HTTP checks

`http_checks` lists probes the hub runs itself, so they test reachability **from the hub**, for example through Traefik:

```json
{"http_checks": [
  {"name": "traefik", "url": "https://example.com/ping"},
  {"name": "immich", "url": "http://immich:2283/api/server/ping", "expect_status": [200], "interval_seconds": 30}
]}
```

| Field | Default / meaning |
| --- | --- |
| `name` | Required unique identifier (host ID rules) |
| `url` | Required `http` or `https` URL, no credentials or fragment. Never shown in the UI, logs or Discord. |
| `interval_seconds`, `timeout_seconds` | `60` (10–3600), `10` (1–60, below the interval) |
| `expect_status` | Empty: any 2xx/3xx passes. Otherwise up to 16 exact codes. |
| `follow_redirects` | `false`: a redirect response is judged itself |
| `tls_warn_days`, `tls_critical_days` | `14`, `3`; certificate expiry thresholds for HTTPS. `0` disables that threshold. |
| `severity` | `critical`; state of a failed probe |

Each probe sends `GET` with certificate verification, discards the body and records status, latency and the leaf certificate's expiry. Failures are reported generically (`timed out`, `connection failed`, `TLS verification failed`, `unexpected status 503`). Conditions `HTTP check` and `TLS certificate` appear in **Needs attention**, the fleet summary and a **HTTP checks** table on **Alerts & Hosts**, and use the same pending period and Discord delivery as host conditions. Results live in memory: after a restart each check reports again after its first probe, and a result older than three intervals is dropped rather than shown as healthy.

### Log presets

`log_presets` defines the Logs tab presets. Each entry has `id` (valid ID, unique, not `raw`), `title` (≤ 64 bytes), `container` (Docker container name), optional `conditions` and optional `group_by`. Conditions are ANDed; each is `{"field": "...", "op": "eq|ne|gt|ge|lt|le", "value": ...}`. `field` and `group_by` are dotted JSON paths of up to four segments (`[A-Za-z0-9_]{1,64}`); `value` is a string (≤ 256 bytes, `eq`/`ne` only) or a number. At most 8 conditions per preset and 32 presets. Lines that are not JSON objects, lack the field or have a different value type never match.

Defaults:

```json
"log_presets": [
  {"id": "traefik-5xx", "title": "Traefik · 5xx errors", "container": "traefik",
   "conditions": [{"field": "DownstreamStatus", "op": "ge", "value": 500}], "group_by": "RouterName"},
  {"id": "traefik-slow", "title": "Traefik · slow requests (> 2s)", "container": "traefik",
   "conditions": [{"field": "Duration", "op": "gt", "value": 2000000000}], "group_by": "RouterName"},
  {"id": "authentik-failed-logins", "title": "Authentik · failed logins", "container": "authentik_server",
   "conditions": [{"field": "action", "op": "eq", "value": "login_failed"}], "group_by": "context.username"}
]
```

The Traefik presets need Traefik's JSON access log on stdout (`accessLog: {format: json}` without `filePath`, so Docker log rotation bounds it). Access lines are logged unredacted: client IPs and full request paths, including query strings.

### Expected containers

`expected_containers`, for example `[{"host":"gateway","name":"traefik"}]`, declares containers that must exist on a configured host. `severity` is `warning` or `critical` (default `critical`); host/name pairs must be unique and the host must be a configured agent. When a **fresh** container snapshot lacks that exact name (without Docker's leading `/`), the host gets the condition `traefik: missing`, which drives dashboard health and Discord like any container condition. Stale snapshots prove nothing, so an offline host reports unavailable contact rather than missing containers. Once the container reappears its normal state applies and a recovery is sent.

### Hub health, heartbeat and self-metrics

`GET /healthz` on the UI listener needs no authentication. It returns `200 ok` when the database answers and no hub subsystem (agent registration, ingestion, notifications, maintenance) reports a problem, otherwise `503 degraded`. It never reveals details; use it for container health checks or a local watchdog. Behind a forward-auth proxy, call it on the private network rather than through the public route.

`heartbeat_url_file` is a dead-man's switch for the hub's own outage. Put an HTTPS push URL (for example healthchecks.io or an Uptime Kuma push monitor; query parameters are allowed) in a separate `0600` file. Every `heartbeat_seconds` (10–3600, default 60) the hub sends `GET` to that URL, **only while `/healthz` would return 200**. Configure the external service to alert when pings stop: that covers a crashed, hung or degraded hub, including broken Discord delivery. The URL is validated at startup, reread for each ping and never logged.

`metrics_token_file` enables `GET /metrics` on the private agent listener in the Prometheus text format. Scrapers send `Authorization: Bearer <token>`; no `X-Host-ID` is needed. The token must differ from every agent credential and cannot submit agent data. Exposed series:

| Metric | Meaning |
| --- | --- |
| `keiryo_up` | 1 when `/healthz` would return 200 |
| `keiryo_ingest_total{endpoint,result}` | Agent requests to `samples`, `otlp`, `state` that were `accepted`, `invalid` or hit a storage `error` |
| `keiryo_agent_rejected_total{reason}` | Requests rejected as `unauthorized` or `busy` |
| `keiryo_otlp_points_rejected_total` | OTLP points reported as partial-success rejections |
| `keiryo_notifications_total{result}` | Discord deliveries `sent` or `failed` |
| `keiryo_db_size_bytes` | SQLite database plus WAL size |
| `keiryo_retention_backlog_seconds` | How far the oldest raw row is past retention; nonzero for long means cleanup is falling behind |
| `keiryo_maintenance_duration_seconds`, `keiryo_maintenance_last_success_timestamp_seconds` | Latest retention pass |
| `keiryo_hosts{health}` | Hosts (first 1,000) by dashboard health |

Counters reset when the hub restarts.

### Agent fields

| Field | Default / meaning |
| --- | --- |
| `host_id` | Required stable identifier, 1–128 letters/digits/`_.-` (starts alphanumeric) |
| `display_name` | Optional display label |
| `hub_url` | Required HTTP(S) origin, private agent listener |
| `otlp_metrics_url` | Optional full HTTP(S) metrics URL; defaults to `hub_url` + `/v1/metrics`. Private state/log requests still use `hub_url`. No URL credentials, query or fragment. |
| `credential_file` | Required separate token file |
| `interval_seconds` | `60` |
| `buffer_samples` | Legacy validated field, accepted for compatibility; metrics use durable time/byte bounds and state is latest-only |
| `queue_database` | `agent.redb`, relative to the configuration directory; keep on persistent local storage |
| `queue_retention_seconds` | `7200`, two hours pending retention for a one-hour connectivity outage plus recovery margin |
| `queue_max_bytes` | `268435456` (256 MiB), queued protobuf payload limit, **not** a physical database-file limit |
| `poll_seconds` | `5`, independent of metric collection |
| `docker_socket` | `/var/run/docker.sock` |
| `exclude_interfaces` | `["lo"]`; exact names |
| `exclude_filesystems` | `[]`; exact mountpoints or filesystem types; pseudo-filesystems already excluded by collector |
| `backup_status_files` | `{}`; job ID → status-file path, at most 64 jobs. Relative paths resolve against agent configuration. Container paths must refer to the read-only host mount. |
| `log_lines`, `log_bytes`, `log_timeout_seconds` | `200`, `262144`, `15`; agent-side upper bounds |
| `log_query_timeout_seconds` | `45` (1–60); agent-side upper bound for lookback/filtered log queries |

No remote configuration or live reload. Deployment tooling may override these same fields without changing application defaults.

Backup status files are regular non-symlink JSON files of at most 4096 bytes. Write them atomically. Schema: `{"version":1,"started_at":1700000000,"finished_at":1700000060,"last_success_at":1700000060,"result":"success"}`. Times are integer Unix seconds. `result` is `running`, `success` or `failure`; running uses `finished_at:0`, successful completion sets `last_success_at` equal to `finished_at`, and failures preserve the previous success time. Invalid or missing files export only an invalid-status observation, without file contents or raw error messages.

Backup observations use gauge metrics `keiryo.backup.status_valid` and `keiryo.backup.result` (unit `1`; result values running=0, success=1, failure=2), plus `keiryo.backup.started`, `keiryo.backup.finished` and `keiryo.backup.last_success` (unit `s`). Each uses the `backup.job` attribute under the authenticated host resource. These are application-specific metrics, not invented standard semantic conventions. They use the existing OTLP exporter and durable outbox, not the private JSON state endpoint. Collector filters must retain these metrics if backup monitoring is enabled. Upgrade the hub before agents; older hubs reject these unsupported metrics.

## OpenTelemetry metrics

The private agent listener accepts **`POST /v1/metrics`**, using `application/x-protobuf` or protobuf JSON (`application/json`), with optional gzip compression. It stays on the configured `agent_listen` port (9081 by default), not a newly exposed 4318 listener. Success is HTTP 200 with an OTLP metrics response. Unsupported/invalid points are reported using OTLP partial-success counts; clients must not retry those exports. Request/response sizes, attribute counts, entity counts and timestamps are bounded.

Every request needs the host's `Authorization: Bearer …` and `X-Host-ID` headers. Every resource must have the same **`host.id`**. Container resources additionally need `container.id`; `host.name` and `container.name` are optional display names. A credential cannot submit a different host's data, including in a multi-resource batch. Multi-host gateway credentials are not supported.

Use the [tested Collector configuration](https://github.com/Connor-Ryan-1998/keiryo/blob/main/tests/otlp/collector.yaml) as a starting point and consult the [exact supported mapping](https://github.com/Connor-Ryan-1998/keiryo/blob/main/tests/otlp/README.md). Adjust its test-only paths, host ID, image filter and pipelines for your deployment. In a normal Collector exporter, configure the hub origin, gzip and the two authentication headers:

```yaml
exporters:
  otlp_http/keiryo:
    endpoint: ${env:KEIRYO_HUB_URL}
    compression: gzip
    headers:
      Authorization: Bearer ${env:KEIRYO_TOKEN}
      X-Host-ID: ${env:HOST_ID}
```

Add `host.id` through a Collector resource processor, using that same `HOST_ID`. Keep the tested metric filter: standard receivers also emit metrics this dashboard does not store. Enable optional `system.memory.limit` and `system.linux.memory.available` for Linux memory charts; free RAM is not substituted for available RAM. Docker `container.cpu.utilization` is already percentage-valued in the tested receiver despite its unit `1`. Choose either that metric or cumulative container CPU time, not both for one container.

Our agent exports raw host CPU/disk/network counters and standard resource attributes. `keiryo.memory.available` is the documented available-memory extension on non-Linux systems. An explicit `otlp_metrics_url` can send metrics to a Collector while private state/log fetching continues against the hub. The configured bearer token is sent to that endpoint too: use a trusted destination and HTTPS or a private encrypted network. OTLP exporter environment variables are not a substitute for this agent's JSON configuration.

Incoming batches merge per measurement rather than replacing the host. Counters use source intervals and persisted baselines; first/reset readings are unavailable, not zero. Delayed counters repair their successor's rate and summary weight. Cumulative host CPU needs the complete supported state set and matching intervals (see the mapping); partial counters never imply CPU zero. Retries are deduplicated by source series and nanosecond timestamp. Missing or stale measurements are not refreshed by another metric or by private-state traffic. Latest metric-derived values expire with raw retention and have persistent per-host bounds. One source group owns each dashboard metric/entity during raw retention: conflicting scopes/resource metadata are rejected rather than silently combined. Source reconfiguration may require allowing raw retention/owner expiry before switching; do not run two producers for one host identity.

Upgraded agents send full private state to `/v1/state`, independently of metric delivery. External collectors can supply numeric container readings without supplying state; such containers remain **unknown**, not implicitly healthy/stopped, and cannot fetch logs. Log controls require a fresh keiryō agent advertising the capability. Private state retains only the newest snapshot in memory; historical snapshots are never replayed after an outage.

### Durable agent metrics

The Rust agent commits each encoded OTLP batch to redb with immediate durability **before** attempting HTTP delivery. It retains original observation timestamps and counter intervals, drains oldest-first and durably deletes only acknowledged batches. Restarting the agent/container resumes pending delivery. A crash after hub acknowledgement but before local deletion can resend a batch; the hub deduplicates identical source-series/timestamp points. This is at-least-once delivery, not exactly-once transport.

The target is recovery through a **one-hour connectivity outage**, with two-hour pending retention and the separate byte ceiling. It depends on successful local commits, adequate disk space, destination acceptance of historical data and sufficient drain throughput. Collection stops while the agent itself is down; local storage cannot survive disk/host loss. The default hub accepts 24-hour-old metrics, but check effective retention and external destinations before rollout.

Expired batches and oldest batches displaced by the byte ceiling are discarded explicitly. An individually oversized batch does not evict existing records. Retryable HTTP failures and malformed success responses retain data; permanent rejection discards that batch, while OTLP partial success reports rejected points and is not retried. Authentication errors can therefore cause loss. Structured stderr events expose queue depth/bytes, expiration/eviction and rejection counts, retries and persistence failures; persistence degradation also appears in private state. Never treat a persistence failure as a successful collection or silently send around the queue.

Queue files are mode 0600; newly created parent directories are restricted. The queue stores metric payloads and host/destination identity, not bearer tokens. A nonempty queue refuses a different host ID or metrics URL: restore the old configuration and drain it first. Token rotation at the same endpoint is supported. Corrupt or unsupported databases are preserved and startup fails rather than deleting history. Clock rollback does not revive expired data; a large forward clock step can expire queued measurements.

The byte ceiling counts protobuf payload only. redb metadata, pages and transaction overhead need additional disk headroom; measure representative hosts and monitor physical file growth. `persistence_failures` counts failures since process startup; discard/rejection totals survive restart in redb. Native tests exercise repeated fixed-size enqueue/drain cycles, not fleet capacity or hardware power-loss guarantees.

During agent upgrades keep the same host/display identity and do not overlap producers. The `keiryo.agent` scope/version remains stable because the hub includes it in source ownership. Before rollback, drain the queue where possible and verify the target version supports its database format. Preserve any undrained database for later resumption, subject to retention expiry. No hub database migration is introduced by the agent itself.

### Upgrade and rollback

Back up the hub data directory first (see [storage and backups](#storage-backups-and-limits)). **Upgrade the hub before agents.** The hub accepts legacy `/v1/samples` traffic alongside OTLP; upgraded agents send numeric metrics only over OTLP and do not automatically fall back. No production image is published or deployment performed by running tests.

Opening an existing database migrates it transactionally to **schema 3**, retaining metrics, sessions and settings. Older hub binaries refuse that schema. Downgrade agents first; rolling the hub back requires a compatible pre-upgrade database backup, with the corresponding loss of post-backup history. Do not delete the live database as an upgrade procedure.

Run the opt-in real Collector check from this repository root with `uv run --locked task test SUITE=otlp-integration`. It runs the stock Collector and test hub/agent on loopback inside one isolated-network Docker container, with read-only host and Docker socket access. The socket is privileged in effect. It observes only containers using the test image and does not restart or reconfigure existing services. The image version is pinned once in the application's Taskfile. Normal `test` includes the deterministic wire-fixture replay without Docker.

## What the UI means

- **Connected/stale/offline** measures agent contact, not proof that the host or its applications are healthy. Missing collection is not a zero reading.
- Host CPU is normalized across all cores (0–100%); idle includes I/O wait. Network/disk rates use counter differences and elapsed time, and are absent on the first observation or counter reset.
- Host memory used is total minus available. Docker memory excludes inactive file cache. Docker CPU uses 100% per core, unlike normalized host CPU.
- Filesystem free space is the collector's available/free reading in bytes. Metric names carry units (`_bytes`, `_bytes_s`, `_seconds`, `_percent`).
- Container state, Docker health status when present, exit code for exited containers (or explicitly unknown), restart count, collection errors and agent version appear in the latest snapshot. Raw state/error observations are also retained; five-minute state summaries keep the last observation in each bucket, not every transition. Numeric histories retain raw observations and weighted summaries with min/max/sample counts; missing observations are not filled in.
- The **Logs** tab queries agents on demand: choose all hosts or one host, a preset and a lookback (`1h`, `6h`, `24h`, `2d`, `7d`), then **Fetch**. "All hosts" only contacts hosts whose latest state lists the preset's container. Agents read the lookback window from Docker, keep JSON lines matching the preset's conditions and return at most `log_lines`/`log_bytes`, newest first. Summary counts come from returned lines only; `≥N` marks a host that hit the limit. Each host reports ok, busy, no response, unavailable or "agent does not support filtered queries" (agents without the `log_query` capability). Results show "oldest available" when Docker retention holds less than the lookback and "incomplete" when the agent ran out of time. Nothing is stored. A host page's **View logs** link opens the Logs tab for that container.
- Log requests fetch a recent snapshot, not a live tail. Log rotation, unsupported Docker logging drivers, stopped/deleted containers or an offline agent may make logs unavailable. Logs are escaped, bounded, and not written to SQLite or application logs.
- The fleet navigation opens separate, bookmarkable views (`?view=overview`, `resources`, `metrics`, or `conditions`), preserving the time range, host filter and host-page offset. Only the selected view is rendered; `/` defaults to **Fleet Overview**.
- **Fleet Overview** provides threshold totals, a condition map, worst-first host readings and CPU sparklines. **Resource Views** adds a peak-CPU heatmap, host-memory treemap (box size = total RAM; colour = usage), and average CPU comparison. **Fleet Metrics** shows fullest filesystems and top CPU/memory/network consumers; network rankings sum received and transmitted bytes/s across collected interfaces. **Alerts & Hosts** shows current threshold, contact, collection and container conditions, not a persistent alert lifecycle, plus HTTP check results. New warning/critical conditions show as pending until they last `alert_pending_seconds`. There are no acknowledgements or hypervisor/VM relationships.
- Host CPU, memory and worst-filesystem readings use the configured `alert_policy` thresholds (default warning **≥80%**, critical **≥90%**). Disk health considers all mounts unless `disk_health_mountpoints` selects specific mounts; no valid selected reading means unavailable, never a fallback to excluded mounts. Stale contact or old measurements make the host unavailable; missing metrics do not become zero or healthy. Known warning/critical readings still surface when another metric is missing. Container conditions use observed state/health and one-shot exit codes, not host CPU thresholds (container CPU can exceed 100%). Rankings and memory treemaps exclude stale readings. Historical filesystem readings remain visible with a last-received warning.
- Fleet totals, filters, charts and rankings cover the current page of up to 100 hosts, not unseen pages. CPU history uses weighted summary averages and bucket peaks, aggregated to about 48 time bins per host (at least one configured summary bucket). Missing buckets remain blank. Hover heatmap cells for both peak and average. Open a host for full CPU/memory/disk, network and container charts, raw metrics, state observations and on-demand logs.
- Charts use locally embedded Apache ECharts with no CDN or frontend framework. Drag/scroll to zoom; use series buttons to hide/show lines. Keyboard users can focus line charts and use arrow keys/Home/End to inspect readings. Tables provide equivalent readings, including an expandable fleet CPU table. Axes use browser-local time; history tables retain UTC. Memory/disk percentages use matching timestamps and entities; summary percentages are ratios of bucket averages. Missing or zero denominators produce no reading.
- The browser uses one authenticated **Server-Sent Events** connection per dashboard. Successful sample commits invalidate the relevant host/fleet views; agents still collect every **60 seconds**. Reconnect resynchronizes from SQLite, and a once-per-minute refresh updates contact freshness even without samples. Updates preserve chart zoom/series choices. Use **Paused** or **Refresh now** to control updates. Updates wait while a dashboard control/chart has focus or a raw table is expanded, and resume on release. Unsupported browsers retain manual refresh.
- Raw host history is bounded to 20,000 numeric points and 1,000 state snapshots; charts warn if either limit is reached. Choose a shorter range rather than assuming partial results cover the window. Rendering retains pixel-bucket extrema and breaks lines across missing intervals. Host container/log controls reflect page load; reload the page to update those controls.

### SSE proxy requirements

Allow streaming `GET /events` on the same authenticated UI origin, without response buffering, and allow at least 15 seconds between heartbeat writes. Do not expose the agent listener or weaken proxy authentication for this endpoint. Streams have a separate `max_requests` connection bound, bounded/coalesced notifications, and write deadlines. Local sessions are rechecked on events/heartbeats; proxy-mode streams reconnect through authentication at least every two minutes. Browser disconnects and hub shutdown release subscribers. Validate streaming through your actual reverse proxy before relying on automatic updates; **Refresh now** remains available if streaming fails.

## Authentication and network boundary

**Proxy mode** requires a trusted remote proxy IP and `X-authentik-username`. Supply the exact proxy IP as `/32` (IPv4) or `/128` (IPv6), not an entire shared Docker subnet. The application does not verify an Authentik JWT; it relies on that protected network hop. The proxy must authenticate users, overwrite client identity headers, and be the only trusted source. Never publish the UI port directly. If the proxy IP changes, update configuration; failure is closed. Browser mutations require same-origin protection. The agent listener ignores proxy user identity and requires its own host-bound bearer token.

**Local mode** has a single admin account, salted password hash, rate-limited login, CSRF protection, opaque expiring sessions and restrictive cookies. Bootstrap requires a **loopback UI binding and loopback `public_url`**. Initialize locally (or through an SSH tunnel), then change the binding/HTTPS URL and restart for remote access. This prevents a public reverse proxy from exposing bootstrap through a private socket peer. After bootstrap, changing the password requires the current password and shares the login rate limit. There is no registration, email recovery, or password-reset endpoint. Keep a secure database backup; offline recovery is an operator procedure, not a public bypass.

**Docker access is privileged in effect.** A read-only bind of the Docker socket does not prevent API mutations by a compromised process. This app only implements required read calls, but root socket access still means host-root risk. The agent also reads host filesystems for host metrics. Do not deploy on machines where that trust is unacceptable.

## Container build

Build from the repository root; no parent repository files are needed:

```sh
docker build -t keiryo:dev .
```

The Dockerfile builds the Go hub and target-platform static Rust agent into one scratch image, supporting Linux amd64 and arm64. The final image contains both executables, standard CA bundle and dependency licence notices under `/licenses`. It contains no deployment configuration or credentials. Linux Rust builds require Docker and trusted Cargo registry TLS; do not disable certificate verification to accommodate a private CA. See [third-party notices](https://github.com/Connor-Ryan-1998/keiryo/blob/main/THIRD_PARTY.md); keiryō itself is licensed under the [Apache License 2.0](https://github.com/Connor-Ryan-1998/keiryo/blob/main/LICENSE).

## Verification

```sh
uv run --locked task test                         # Rust tests, Go unit/race tests and real native preview
uv run --locked task lint                         # Rust formatting and Clippy
uv run --locked task test SUITE=recovery           # one-hour replay/migration, including lost acknowledgement
uv run --locked task test SUITE=ui                 # chart logic tests; Node.js 18+
uv run --locked task test SUITE=browser            # synthetic fleet + Chromium; pinned Playwright via uv
uv run --locked task build                        # native + Linux amd64/arm64
uv run --locked task build TARGET=native          # native hub + Rust agent; used by preview/browser
uv run --locked task test SUITE=integration        # Linux test binary in local Docker
uv run --locked task bench                        # synthetic SQLite benchmark
```

On Linux distributions that install Go Task as `go-task`, substitute that name for `task`.

Use `task --list` for public interfaces and selector choices. `test` defaults to
`SUITE=unit`; other focused suites are `go`, `agent`, `otlp`, `otlp-integration`,
and `preview`. Docker/browser checks are never part of the default suite.
`build` defaults to `TARGET=all`; `TARGET=linux ARCH=amd64|arm64` builds one
platform (architecture defaults to the Docker server), and `TARGET=agent-native`
builds only the Rust agent. `format COMPONENT=go|agent` defaults to Go;
`lock` updates the Rust lockfile only after intentional manifest changes.
Unknown selectors fail. Run different test suites as separate invocations:
Task variables apply to every command in a single invocation.

The optional browser task requires a Playwright Chromium installation (`uv run --locked --with playwright==1.57.0 python -m playwright install chromium`) or `MONITORING_CHROME` pointing to an existing Chromium/Chrome executable. Browser tests use temporary configuration, credentials and SQLite data, never your deployed hub. Set `MONITORING_SCREENSHOT` to retain a synthetic fleet screenshot.

The integration task cross-compiles locally for the Docker server architecture; it needs the pinned Go test image, host PID visibility, and Docker socket. It drops all capabilities, isolates networking, and runs read-only. It exercises metric delivery and the complete UI/hub/agent log flow without changing host daemon/system configuration. Unit tests use the race detector; the cross-compiled Linux integration binary does not. Native production readings and production network lifecycle still require a real-host trial.

Synthetic benchmarks on Apple M4 Pro, darwin/arm64 (not deployed agent/hub measurements):

| Workload | Upload time | Test-process RSS |
| --- | --- | --- |
| 4 hosts, 8 containers/host | ~0.50 ms | ~35 MiB |
| 16 hosts, 8 containers/host | ~0.50 ms | ~35 MiB |
| 64 hosts, 8 containers/host | ~0.54 ms | ~36 MiB |

The fleet harness includes bearer authentication, JSON validation, 18 metrics/sample, SQLite writes, and periodic UI/history reads, in process without network latency. RSS includes the Go test process and is not the deployed hub's RSS. Single-metric store writes were ~106 µs/upload with ~3.5 KiB allocated/upload. These are not a capacity guarantee; measure actual fleet CPU, RAM, disk growth and retention costs.

## Storage, backups and limits

SQLite uses WAL, serialized writes, indexed bounded history reads, transactional acknowledgements and upload deduplication. Summaries update in the same transaction as raw samples, so retries cannot count twice. Delayed samples older than raw retention are rejected. Cleanup runs every minute in bounded chunks and repeats them until the backlog is drained or a 10-second budget is spent; any remainder carries over to the next pass. The storage target prunes oldest retained data under pressure and requires spare disk for WAL/index/freelist overhead; it is not a hard filesystem quota. Freed SQLite pages can remain in the database file for reuse.

For a simple safe backup: stop the hub cleanly, copy its **entire data directory** including any WAL/SHM files, then restart it. Do not copy just the main `.db` from a running hub. Alternatively use SQLite's online backup API with appropriate tooling outside this application. Test restoring to an isolated hub before relying on backups. Configuration and credential files need their own secure backup. Restore file ownership/permissions and use a compatible application/schema version.

Durable delivery covers committed batches within the configured age/byte bounds, not disk loss, permanent rejection or time while collection is stopped. The Docker collector caps each pass at 512 containers and reports truncation; larger single-host deployments need that bound exposed/configured and tested. Network-container recreation may require agent recreation; the exact production lifecycle is not validated by isolated-network tests. No HA/cluster, notifications, arbitrary metric plugins, central log archive, container management, configurable dashboards or historical metrics/log import.
