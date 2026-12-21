# anonde Helm chart

Runs the anonde server on Kubernetes as one Deployment behind a
ClusterIP Service. The same chart deploys either release image:

| `variant` | Image | What you get |
|---|---|---|
| `patterns` (default) | `ghcr.io/anonde-io/anonde` | Pure Go, regex + checksum recognizers. No NER, no PDF endpoint. 512 Mi with the defaults. |
| `ner` | `ghcr.io/anonde-io/anonde-ner` | Adds the GLiNER PII model (person, organization, location), PDF redaction and OCR. ~2.7 Gi with the defaults. |

The default image tag is the chart's `appVersion`. Release tags carry no
`v` prefix (`0.2.0`, `0.2`, `latest`, `sha-<short>`).

> anonde has **no built-in authentication**, and its reveal endpoints
> return the original PII. Keep the Service internal and put your own
> gateway or mTLS in front of it (see `SECURITY.md`). The chart ships
> no Ingress for that reason.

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
| readiness | `GET /healthz` | After startup it fails only when `ANONDE_MAX_CONCURRENT_REQUESTS` is saturated (HTTP 429), which takes the pod out of the Service until a slot frees. |
| liveness | TCP connect | Every HTTP route sits behind the concurrency cap, so an HTTP liveness check would fail on a busy pod (long PDF jobs, for example) and the kubelet would restart it mid-request, emptying an in-memory vault. `probes.liveness.type=http` switches to `GET /v1/health` if you accept that; each probe then also writes an audit-log line. |

## Sizing

`resources: {}` (the default) lets the chart size memory so that the
concurrency cap, filled with worst-case bodies, fits in the pod. The
factors were measured on the 0.2.0 images with PII-dense input (an
entity every few bytes) and the limits below were then load-tested
without swap:

- Request budget = 64 MiB + body MiB x (40 + 20 x (cap - 1)). One
  request peaks at about 40x its body size; each further concurrent one
  adds about 20x.
- `patterns`: limit = max(512Mi, budget x 10/9), `GOMEMLIMIT` = 90% of
  it. Defaults: cap 16, **1 MiB body cap**, 512Mi.
- `ner`: `GOMEMLIMIT` = budget + 256 MiB; limit = `GOMEMLIMIT` x 10/9 +
  900 MiB per `gliner.poolSize` instance (FP32 model) + 840 MiB when the
  PDF endpoint is on. Defaults: cap 2 (`ceil(1.5 x poolSize)`), 10 MiB
  body cap, 2762Mi.

The patterns default body cap (`config.maxContentBytes`) is 1 MiB, not
the server's 10 MiB: sixteen 10 MiB worst-case requests would need
several GiB. Raising the body cap, the concurrency cap or the pool size
raises the memory automatically. `maxContentBytes` takes bytes (an
integer), not `10Mi`.

Memory request = limit. CPU request `250m` (patterns) or `1` (ner); no
CPU limit, because throttling stalls inference. Setting `resources`
yourself replaces all of this, and the chart then sets no `GOMEMLIMIT`
(add one with `extraEnv`).

### Retention

With the in-memory vault and no TTL (the server default), every
anonymization stays in memory until the pod restarts, so memory grows
with traffic until the pod reaches its limit and is restarted, which
empties the vault. For long-running pods set `config.vaultTTL` and
`config.storeTTL` (Go durations such as `24h`), or enable persistence.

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

## Replicas

Each pod has its own vault: a reveal has to reach the pod that minted the
token. With `replicaCount > 1` the Service defaults to
`sessionAffinity: ClientIP`. If clients change IP between the anonymize
and the reveal call, route by tenant and anonymization id in your own
gateway.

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
`ANONDE_RECOGNIZERS_CONFIG` at it. Changing the content rolls the pod.
Use `recognizersConfig.existingConfigMap` to bring your own. Images up to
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

## Security context

The images declare no user. The chart runs the container as UID/GID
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
`extraEnv` (or `extraEnvFrom` for Secrets), for example
`GLINER_THRESHOLD`, `ANONDE_ORT_INTRA_OP_THREADS` or
`ANONDE_OPENAI_API_KEY`. See `values.yaml` for every option.
