# Telemetry

anonde sends an anonymous heartbeat once every 24 hours so we can see
which deployment shapes (patterns vs NER, OS / arch, backend mix) and
which entity types are in active use, and prioritise the roadmap
against real signal rather than guesswork.

Disable with `ANONDE_TELEMETRY=off` or `ANONDE_OFFLINE=1`.

A random install ID is persisted under anonde's data directory and
reused across restarts: `$ANONDE_DATA_DIR/install_id` when that anchor
is set, else `$XDG_DATA_HOME/anonde/install_id`, else
`~/.local/share/anonde/install_id`.

Fields sent:

| Field | Example |
|---|---|
| `install_id` | `8a17c…b3` |
| `version` | `f684298` |
| `build_tag` | `default` or `ner` |
| `os` / `arch` | `linux` / `amd64` |
| `backend` | `patterns`, `gliner`, … |
| `uptime_seconds` | `86400` |
| `request_count` | `1245` |
| `error_count` | `3` |
| `entity_counts` | `{"PERSON": 412, "EMAIL_ADDRESS": 89}`. Only the entity types of the built-in recognizers are sent by name. Findings of your own recognizers (from `ANONDE_RECOGNIZERS_CONFIG`, whatever type they emit, or ad-hoc recognizers sent to `/presidio/analyze`), and any other type that is not built in, are counted under `CUSTOM`, so type names you or a client made up never leave the host. Local Prometheus metrics keep the real names of config-file recognizers; ad-hoc `/presidio/analyze` findings are recorded there as `CUSTOM` too. |
| `p95_latency_ms` | `42.1` |
| `activated_anonymize` | `true` once any create-anonymization request has succeeded since the process started |
| `activated_reveal` | `true` once any reveal request has succeeded since the process started |

No input text, output text, token values, vault contents, IP
addresses, hostnames, tenant IDs, document IDs, actors, or purposes
are sent. The wire payload is defined in
[`internal/telemetry/payload.go`](../internal/telemetry/payload.go) and
enforced by a unit test.

Override the endpoint with `ANONDE_TELEMETRY_URL`.
