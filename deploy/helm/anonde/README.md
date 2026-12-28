# anonde Helm chart

Runs the anonde server on Kubernetes as one Deployment behind a
ClusterIP Service. The same chart deploys either release image:

| `variant` | Image | What you get |
|---|---|---|
| `patterns` (default) | `ghcr.io/anonde-io/anonde` | Pure Go, regex + checksum recognizers. No NER, no PDF endpoint. 768 Mi with the defaults. |
| `ner` | `ghcr.io/anonde-io/anonde-ner` | Adds the GLiNER PII model (person, organization, location), PDF redaction and OCR. ~4.9 Gi with the defaults, ~2.4 Gi with `pdf.enabled=false`. |

The default image tag is the chart's `appVersion`. Release tags carry no
`v` prefix (`0.2.0`, `0.2`, `latest`, `sha-<short>`).

> anonde has **no built-in authentication**, and its reveal endpoints
> return the original PII. Keep the Service internal and put your own
> gateway or mTLS in front of it (see `SECURITY.md`). The chart ships
> no Ingress for that reason. ClusterIP alone is not an access boundary:
> any pod in the cluster can reach it. See [Network policy](#network-policy).

## Install

From a checkout of the repository:

```bash
# patterns-only
helm install anonde ./deploy/helm/anonde

# NER image
helm install anonde ./deploy/helm/anonde --set variant=ner

# try it
kubectl port-forward svc/anonde 8081:8080
curl -s http://localhost:8081/v1/health
```

The NER pod verifies and warms its model before it reports ready, and
the image is large, so the first start takes noticeably longer than the
patterns image.

## Health probes

| Probe | Check | Why |
|---|---|---|
| startup | `GET /healthz` | 503 while the NER verification and warmup run, 200 once they pass. Budget: 1 min for `patterns`, 11 min for `ner` (5 min verification timeout + 5 min warmup timeout + 1 min). |
| readiness | off by default | The startup probe gates boot; without a readiness probe the pod turns ready once it passes. `GET /healthz` sits behind `ANONDE_MAX_CONCURRENT_REQUESTS`, so after startup a readiness probe would fail only on a full cap (HTTP 429), take the busy pod out of the Service and send its clients to a pod that cannot reveal their tokens. Enable `probes.readiness` if you turn the startup probe off. |
| liveness | TCP connect | Every HTTP route sits behind the concurrency cap, so an HTTP liveness check would fail on a busy pod (long PDF jobs, for example) and the kubelet would restart it mid-request, emptying an in-memory vault. `probes.liveness.type=http` switches to `GET /v1/health` if you accept that; each probe then also writes an audit-log line. |

## Sizing

Unless `resources` sets a memory request or limit, the chart plans the
pod's memory so that the concurrency cap filled with worst-case requests
fits next to a reserve for retained state, and sets `GOMEMLIMIT` so the
Go GC works inside that plan. The factors were measured on the 0.2.0
images with PII-dense input (an entity every few bytes), and the
resulting limits were load-tested without swap over repeated rounds:

| Term | Value |
|---|---|
| In-flight requests | 64 MiB + body MiB x (40 + 20 x (cap - 1)); x 1.5 with persistence (bbolt) |
| Retained state | `retainedMemoryMiB`: 256 (patterns) / 512 (ner) |
| Go runtime / analyzer | 32 MiB (patterns) / 256 MiB (ner) |
| `GOMEMLIMIT` | sum of the three rows above |
| Limit | `GOMEMLIMIT` x 10/9 (patterns: at least 512Mi) |
| NER model | + 900 MiB per `gliner.poolSize` instance (FP32) |
| NER PDF endpoint | + 840 MiB (signature model + tesseract) + 1100 MiB (ONNX Runtime arena kept after the first PDF) + 550 MiB per further concurrent request |

Defaults: patterns 768Mi (993Mi with persistence), cap 16, **1 MiB body
cap**; ner 4981Mi (2491Mi with `pdf.enabled=false`), cap
`ceil(1.5 x poolSize)`, 10 MiB body cap. Raising the body cap, the
concurrency cap, the pool size or the reserve raises the memory
automatically.

The patterns default body cap (`config.maxContentBytes`) is 1 MiB, not
the server's 10 MiB: sixteen 10 MiB worst-case requests would need
several GiB. `maxContentBytes` takes bytes (an integer), not `10Mi`.

Memory request = limit. CPU request `250m` (patterns) or `1` (ner); no
CPU limit, because throttling stalls inference. Keys you set in
`resources` are merged over the plan (raising `requests.cpu` keeps the
memory plan); a memory request or limit of your own turns the plan and
`GOMEMLIMIT` off.

### Retention

The in-memory vault and store have no size bound: every anonymization
stays in memory until its TTL passes or the pod restarts (the server
default is no TTL). Once that state outgrows `retainedMemoryMiB`, the pod
is OOM-killed, which empties the vault. Measured on 0.2.0, the 256 MiB
patterns reserve held 96 PII-dense 1 MiB requests. Size the reserve for
your traffic over the TTL window (`config.vaultTTL`, `config.storeTTL`,
Go durations such as `24h`), or enable persistence: with bbolt the
entries live on disk and the same load test ran ten rounds without
growth trouble.

## Persistence

By default the vault is in memory: tokens cannot be revealed after a pod
restart, and each replica has its own vault.

`persistence.enabled=true` switches to the bbolt vault
(`STORE_BACKEND=bbolt`) on a PersistentVolumeClaim mounted at
`/var/lib/anonde`. Because the database holds the original PII, the chart
requires an encryption key:

```bash
kubectl create secret generic anonde-vault-key \
  --from-literal=ANONDE_VAULT_KEY="$(openssl rand -base64 32)"

helm install anonde ./deploy/helm/anonde \
  --set persistence.enabled=true \
  --set vault.encryptionKey.existingSecret=anonde-vault-key
```

With persistence on, `replicaCount` must be 1 and the Deployment uses the
`Recreate` strategy (bbolt holds a file lock). The claim the chart
creates carries `helm.sh/resource-policy: keep`, so `helm uninstall`
leaves the vault in place; delete the PVC by hand when you are done with
it.

Without persistence the default strategy is a RollingUpdate with
`maxSurge: 0` and `maxUnavailable: 1`: a rollout empties the in-memory
vault either way, and a surge pod would need a second full memory slot
on the node. Set `strategy` to change it.

## Shutdown

The server stops at once on SIGTERM; it does not drain. The chart adds a
`preStop` sleep (`preStopSleepSeconds`, default 10) so the pod keeps
serving while Kubernetes takes it out of the Service, and sets
`terminationGracePeriodSeconds` to the sleep plus 30. A request still
running when the sleep ends is cut off, so raise the sleep to cover your
longest request (PDF/OCR jobs). The sleep action needs Kubernetes 1.30 or
later; the images have no shell for an exec hook, so older clusters get
no drain window.

## Replicas

Each pod has its own vault: a reveal has to reach the pod that minted the
token. With `replicaCount > 1` the Service defaults to
`sessionAffinity: ClientIP` with a timeout of 86400 seconds
(`service.sessionAffinityTimeoutSeconds`, the Kubernetes maximum). A
client idle for longer, or one that changes IP between the anonymize and
the reveal call, can reach another pod: route by tenant and
anonymization id in your own gateway.

## Custom recognizers

```yaml
image:
  tag: "<a release newer than 0.2.0>"
recognizersConfig:
  enabled: true
  content: |
    version: 1
    # see docs/CONFIG.md for the schema
```

The chart writes the file to a ConfigMap, mounts it read-only and points
`ANONDE_RECOGNIZERS_CONFIG` at it. The server exits at boot on an empty
file or one without `version: 1`, so the chart refuses to render either.
Changing `content` rolls the pod. Use
`recognizersConfig.existingConfigMap` to bring your own; the server
reads the file once at boot, so restart the pod after editing that
ConfigMap. Images up to
0.2.0 do not read the variable, so the chart refuses to render with such
a tag rather than silently dropping your recognizers. It cannot check
`latest`, `sha-...` tags or digests; confirm the config is loaded in the
server log.

## Metrics

`metrics.enabled=true` starts the Prometheus listener (`METRICS_BIND`) on
port 9090 and a separate `<release>-metrics` ClusterIP Service, so
`/metrics` is never reachable through the API Service.
`metrics.serviceMonitor.enabled=true` also creates a ServiceMonitor
(Prometheus Operator CRDs required) and implies `metrics.enabled`.

## Network policy

`networkPolicy.enabled=true` adds a NetworkPolicy that admits traffic to
the API port only from `networkPolicy.from` and to the metrics port only
from `networkPolicy.metricsFrom` (NetworkPolicyPeer lists; empty means
pods in the release namespace). It needs a network plugin that enforces
NetworkPolicy.

```yaml
networkPolicy:
  enabled: true
  from:
    - namespaceSelector:
        matchLabels:
          kubernetes.io/metadata.name: gateway
```

## Security context

The images run as root by default. The chart runs the container as UID/GID
65532 with a read-only root filesystem, no capabilities, no privilege
escalation and the `RuntimeDefault` seccomp profile. The server writes to
two volumes only: the data dir (`/var/lib/anonde`, an emptyDir unless
persistence is on) and `/tmp` (PDF rasterisation and OCR scratch space;
cap it with `tmpSizeLimit`). Service links are disabled so a Service
named `anonde` cannot inject `ANONDE_*` variables into the server's
environment.

## Telemetry

The server sends an anonymous 24 h heartbeat by default
(`docs/TELEMETRY.md`). `telemetry.enabled=false` turns it off;
`telemetry.offline=true` sets `ANONDE_OFFLINE=1`. Without persistence the
install id lives in an emptyDir, so every new pod reports as a new
install.

## Other settings

Any variable from `docs/DEPLOYMENT.md` the chart does not model goes in
`extraEnv`, for example `GLINER_THRESHOLD` or
`ANONDE_ORT_INTRA_OP_THREADS`. The chart refuses a variable it sets
itself; set the matching value instead. Keep secrets such as
`ANONDE_OPENAI_API_KEY` out of the values: read them from a Secret.

```yaml
extraEnvFrom:
  - secretRef:
      name: anonde-openai   # holds ANONDE_OPENAI_API_KEY
```

See `values.yaml` for every option.
