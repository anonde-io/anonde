# Deployment

anonde ships two Docker variants of the same `cmd/anonde` HTTP service. Pick per workload.

| File | What it ships | Image size (compressed) | When to use |
|---|---|---:|---|
| `Dockerfile.anonde` | Pure Go binary, no NER, no CGO | ~12 MB | patterns-only deployments; max throughput |
| `Dockerfile.anonde-ner` | Same binary + libonnxruntime + baked GLiNER BASE model, plus tesseract, poppler and the signature model for the PDF endpoint | 1.19 GB | production: detects PERSON/ORG/etc. via GLiNER. Misses 11.1% of gold PII spans across 29 gold-annotated corpora ([bench](../bench/REPORT_MATRIX.md)). |

Image sizes are those of the published 0.2.0 linux/arm64 images
(`ghcr.io/anonde-io/anonde:0.2.0` and `ghcr.io/anonde-io/anonde-ner:0.2.0`)
as Docker 29 reports them: the compressed size is what `docker pull`
downloads (12.4 MB and 1.19 GB). With Docker's containerd image store,
the NER image then takes 2.66 GB of disk. Since 0.2.0 the only change
to the Dockerfiles' build steps is ONNX Runtime 1.31.1 (was 1.26.0) in
the NER image, whose linux/arm64 library is 25.3 MB (was 19.5 MB)
before compression; the amd64 images were not measured.

## Running a variant

Two peer entry points; both build the same image you'd ship.

| Workflow | Patterns | NER |
|---|---|---|
| Make | `make docker-run` | `make docker-run-ner` |
| Compose | `docker compose --profile patterns up` | `docker compose --profile ner up` |
| Raw docker | `docker build -f Dockerfile.anonde -t anonde:patterns . && docker run --rm -p 8081:8080 anonde:patterns` | see [`Dockerfile.anonde-ner`](../Dockerfile.anonde-ner) header |

Compose profiles are mutually exclusive: only one runs per `docker compose up`. Both publish the API on `${ANONDE_PORT:-8081}`; the NER profile additionally exposes Prometheus on `${METRICS_PORT:-9090}`. Each profile mounts a named volume at `/var/lib/anonde`; models are baked into the NER image. To keep the vault across restarts, add `STORE_BACKEND: bbolt` and `ANONDE_VAULT_KEY` to the service's `environment:` in `docker-compose.yml` (variables set in your shell are not passed through). Without the key the vault is written in plaintext (see "Vault + request limits" below).

For Kubernetes, see [Kubernetes (Helm)](#kubernetes-helm).

## NER image internals

- Runtime base is `debian:bookworm-slim` (glibc for libonnxruntime, plus `poppler-utils` and `tesseract-ocr` for the PDF endpoint). The patterns-only image runs on `gcr.io/distroless/static-debian12`.
- At build time, fetches onnxruntime 1.31.1 (`ARG ONNXRUNTIME_VERSION`) from its GitHub release, or from the `Microsoft.ML.OnnxRuntime` NuGet package if GitHub fails, checks the library against a pinned SHA256 per architecture (amd64, arm64), and installs it at `/lib/libonnxruntime.so.1` (`ORT_SO_PATH`). A library you point `ORT_SO_PATH` at yourself must be ONNX Runtime 1.31 or newer.
- Bakes the GLiNER FP32 ONNX (`GLINER_ONNX_FILE=onnx/model.onnx`) and tokenizer, and the YOLOS signature model, into `/models/`, so startup needs no outbound network.
- At boot the server verifies that the model loads and detects (fail-closed, see `ANONDE_ALLOW_NER_FALLBACK` below). The image does not set `WARMUP_ON_START`; set `WARMUP_ON_START=1` to also prime every pool instance before the first request.

The boot verification runs the NER recognizer once, which loads its ONNX session before `/healthz` reports ready (the listener is already up, so route traffic on `/healthz`). With a pool (`GLINER_POOL_SIZE` ≥ 2), set `WARMUP_ON_START=1` so every instance is loaded before traffic; otherwise the first requests that reach a cold instance can take 5 to 30 s. Warm calls take about 10 to 100 ms each.

In-memory vault and store are cleared on each redeploy, so a token issued under one variant cannot be revealed after switching to the other.

## Env vars

### Analyzer backend selection

`ANALYZER_BACKEND` picks the NER stack. Defaults to `patterns` (no NER, the small image's behaviour).

| Value | What it does | Build requirement |
|---|---|---|
| `patterns` | No NER. 127 regex/checksum pattern recognizers only. | default Go build |
| `gliner` | One GLiNER PII recognizer (span decoder, BASE model). | `-tags ner` + CGO |
| `gliner-flat` | One GLiNER recognizer with the flat / token decoder (LARGE-style 4-input BIO ONNX exports). | `-tags ner` + CGO |

### NER variant (defaults wired in `Dockerfile.anonde-ner`)

```bash
ANALYZER_BACKEND=gliner
GLINER_MODELS_DIR=/models
GLINER_MODEL=knowledgator/gliner-pii-base-v1.0
GLINER_ONNX_FILE=onnx/model.onnx        # FP32 (production)
GLINER_THRESHOLD=0.40
ORT_SO_PATH=/lib/libonnxruntime.so.1    # arch-neutral path; image is multi-arch; ORT >= 1.31
```

> **Model default note.** The bare `-tags ner` binary's `gliner` backend defaults to the multilingual `onnx-community/gliner_multi_pii-v1` when `GLINER_MODEL` is unset. The shipped NER images and the recommended production config pin `knowledgator/gliner-pii-base-v1.0` via `GLINER_MODEL` (the documented production default) — set it explicitly if you run your own binary.

The NER image bakes in only the FP32 file, and its `GLINER_ONNX_FILE` wins over `GLINER_QUANT`, so INT8 on that image needs a rebuild with `GLINER_ONNX_FILE=onnx/model_quint8.onnx` in both ENV blocks of `Dockerfile.anonde-ner`. A binary you run yourself, with `GLINER_ONNX_FILE` unset, picks the per-repo quantized file with `GLINER_QUANT=int8` (`onnx/model_quint8.onnx` for knowledgator, `onnx/model_quantized.onnx` for onnx-community). INT8 is a smaller model file at the cost of ~6pp Σ ALL leak rate on multilingual legal / clinical text (measured in the bench matrix).

| Var | Default | What |
|---|---|---|
| `GLINER_QUANT` | `fp32` | ONNX precision selector: `fp32` (production, lowest leak), `int8` (smallest, ~6pp more leak), or `fp16`. Auto-resolves the conventional filename per HF repo; `GLINER_ONNX_FILE` overrides it with an explicit in-repo path. (Note: `fp16` is currently rejected by onnxruntime for `gliner-pii-base-v1.0`; use `fp32`.) |

### Pool sizing (concurrency under load)

Each `GLiNERRecognizer` serialises its `Analyze()` calls on an internal mutex (the ONNX session isn't safe for concurrent `Run()`). For multi-request concurrency, opt into N-instance pools:

| Var | Default | What |
|---|---|---|
| `GLINER_POOL_SIZE` | 1 (single recognizer) | Integer ≥ 2 → builds an N-instance pool for the BASE recognizer (`gliner`) or the FLAT recognizer (`gliner-flat`). |
| `WARMUP_ON_START` | unset | `1` fires a startup Analyze + pre-warms every pool instance in parallel, so the first user requests don't pay 5–30 s cold init per instance. |

Memory cost is the binding constraint: about 900 MiB per FP32 BASE instance (measured on the 0.2.0 image; a LARGE flat instance needs more and was not measured), on top of the server's own memory and the in-flight requests below. The Helm chart's [memory plan](../deploy/helm/anonde/README.md#sizing) adds these terms up, with factors measured on the 0.2.0 images; its formula works for any host.

### HTTP concurrency budget

**The default is unlimited. Set `ANONDE_MAX_CONCURRENT_REQUESTS` on any
internet-facing or memory-constrained deployment.** With no cap, a burst of
concurrent requests fans out to a goroutine per candidate recognizer per
request, so live goroutines scale as `requests × recognizers`, and a
request holds many times its body size in memory. Measured on the 0.2.0 images with PII-dense input
(an entity every few bytes), the worst case is

```
peak in-flight memory ≈ 64 MiB + body MiB × (40 + 20 × (cap − 1))
```

where `body` is `MAX_CONTENT_BYTES` and `cap` is
`ANONDE_MAX_CONCURRENT_REQUESTS`; multiply by 1.5 with the bbolt store.
At the 10 MiB default body cap, a cap of 16 can pin
64 + 10 × (40 + 20 × 15) = 3,464 MiB before any NER model is loaded.

| Var | Default | What |
|---|---|---|
| `ANONDE_MAX_CONCURRENT_REQUESTS` | unset (no limit) | Integer ≥ 1 caps in-flight requests at the HTTP layer. Over-cap requests return `HTTP 429 Too Many Requests` with `Retry-After: 1` immediately (no queueing). |

Recommended starting points:

| Variant | Suggested value | Reasoning |
|---|---|---|
| Patterns-only | `8 × vCPU` (e.g. `16` on a 2-vCPU box) | Regex fan-out is CPU-bound and sub-millisecond; concurrency is limited by cores, not by a model. |
| NER (GLiNER) | `1.5 × GLINER_POOL_SIZE` | GLiNER pool instances serialise their inference; a little headroom over the pool lets a burst get a fast 429 instead of a deep mutex queue. Memory-bound, not CPU-bound. |

Hard ceiling on any host: pick the cap and `MAX_CONTENT_BYTES` so the formula
above, plus the server's own memory and any NER model instances, fits in the
RAM you have. On a small VM, lower `MAX_CONTENT_BYTES` rather than the cap:
the Helm chart's patterns default is a 1 MiB body cap with a cap of 16,
which the formula puts at 404 MiB of in-flight memory.

### ORT session tuning

Applies to every GLiNER recognizer (single + pooled). Defaults match onnxruntime's built-in choices; set explicitly only when you have evidence to.

| Var | Default | What |
|---|---|---|
| `ANONDE_ORT_INTRA_OP_THREADS` | ORT default (≈ num cores) | Threads used inside one ONNX op (matmul / attention). Set lower if you want to leave cores for HTTP serving; set explicitly to mismatch host vCPU detection. |
| `ANONDE_ORT_INTER_OP_THREADS` | ORT default (1) | Threads used to run independent ops in parallel. Rarely worth tweaking for GLiNER; its compute graph is mostly sequential. |
| `ANONDE_ORT_GRAPH_OPT_LEVEL` | ORT default (`basic`) | One of `disabled`, `basic`, `extended`, `all`. Higher levels can shave 5–15% per inference at the cost of longer first-call init. Try `extended` first; `all` may break on specific ONNX exports. |

### GLiNER / NER tuning

These knobs change detection behaviour and output, not just performance. Defaults are tuned for recall; reach for them when you see specific false positives or want a stricter precision profile.

| Var | Default | What |
|---|---|---|
| `ANONDE_ALLOW_NER_FALLBACK` | unset (fail-closed) | When an NER backend is selected but the model can't load/verify, the server **exits** rather than silently serving patterns-only under a NER label. Set `1` to instead log a loud ERROR and degrade to patterns-only (reduced recall, PII leaks possible). Off is the safe default for a redaction tool. |
| `GLINER_THRESHOLD` | recognizer default (`0.40`) | Global span-confidence floor. The single highest-impact GLiNER knob. Multilingual variants usually want lower (~0.25); the English base ~0.40. |
| `GLINER_PERSON_THRESHOLD` | unset | Per-class override for `PERSON`. Used directly (not `min()`'d), so you can raise a noisy class above the global floor to cut false positives. |
| `GLINER_ORG_THRESHOLD` | unset | Per-class override for `ORGANIZATION`. |
| `GLINER_LOCATION_THRESHOLD` | unset | Per-class override for `LOCATION`. |
| `GLINER_NRP_THRESHOLD` | unset | Per-class override for `NRP` (nationality / religion / political group). |
| `GLINER_STRICT` | unset (off) | `1` enables the bench-picked STRICT precision profile: per-class floors (PERSON `0.50`, ORG/LOC/NRP `0.55`) for any class without an explicit override, **and** the structural shape filter (see below). |
| `GLINER_SPAN_FILTER` | unset (money guard on) | The NER path always runs a universal **money guard** (drops currency-amount `ID`/`POSTAL_CODE` spans; bench-proven leak-safe on every corpus). `1` additionally enables the opt-in **structural shape filter** (UUID / locale / semver / model-slug / hex / base64 / SCREAMING_SNAKE on fuzzy types + stoplist) — a precision tool that trades recall on PII-dense traffic, so it is off by default. Implied on by `GLINER_STRICT=1`. `GLINER_LABEL_SET=legal` applies this filter plus the legal role/statute/exhibit profile automatically. |
| `GLINER_STOPLIST` | empty | Comma-separated extra denylist terms appended (lower-cased) to the shape filter's built-in stoplist. Only effective when the shape filter is on. |
| `GLINER_POOL_SIZE` | 1 (single recognizer) | Integer ≥ 2 builds an N-instance pool for the BASE recognizer to serve concurrent requests (each instance serialises its own ONNX session). Sized against RAM, not vCPU — see Pool sizing above. |
| `WARMUP_ON_START` | unset | `1` fires one startup Analyze and pre-warms every pool instance in parallel, so the first user requests don't each pay the 5–30 s cold ONNX init. Recommended for any NER deploy behind a load balancer. |
| `ANONDE_NER_VERIFY_TIMEOUT` | `5m` | Timeout for the boot-time fail-closed NER verification (above). Raise on slow disks / cold model caches; lower for a tighter boot SLA. |
| `ANONDE_WARMUP_TIMEOUT` | `5m` | Timeout for the `WARMUP_ON_START` priming call. |

### Detection (both variants)

| Var | Default | What |
|---|---|---|
| `ANONDE_RECOGNIZERS_CONFIG` | unset | Path to a YAML file that adds custom recognizers (regex or deny list) and turns built-in ones off, without a rebuild. Read once at boot; the server exits with `file:line` errors if anything in it is invalid. The boot log lists what it added and disabled, and the `anonde_config_recognizers` gauge reports how many recognizers it added. Schema and examples: [CONFIG.md](CONFIG.md). |
| `ANONDE_TEXT_NORMALIZATION` | on | Before detection, zero-width characters are removed and full-width letters, digits and symbols are folded, and the pattern recognizers (not NER) read a no-break space between digits as a space, so an e-mail split by a zero-width space, an IBAN typed in full-width digits or an ID grouped with no-break spaces is still found; findings keep offsets into the original text. `off`, `0`, `false` or `no` turns it off, `on`, `1`, `true` or `yes` keeps it on (case-insensitive); any other value is logged and ignored, and normalization stays on. It is set for the whole server, never per request, and covers every surface that analyzes text: `/v1/anonymizations`, `/v1/synthesize`, `/v1/analyses`, `POST /v1/anonymizations/pdf`, `POST /v1/chat/completions` and `/presidio/analyze`. Turning it off is logged at boot. (`anonde-scan` always normalizes.) |

The Presidio-compatible API under `/presidio/` is always mounted, on the
same port, body cap and concurrency limit as `/v1/`, and with no
authentication of its own: see [PRESIDIO_COMPAT.md](PRESIDIO_COMPAT.md).
The boot log says so:

```text
presidio-compatible REST enabled at /presidio/ (stateless: no vault or store writes, no tokens)
```

Every surface shares one default score threshold, `0.3`, used when a
request sends none: `/v1/`, `/presidio/analyze`, the PDF endpoint, and the
boot warnings for low-scoring custom recognizers. `anonde-scan` uses the
same default for `--threshold`.

### Vault + request limits (both variants)

| Var | Default | What |
|---|---|---|
| `ANONDE_VAULT_TTL` | `0` (no expiry) | token ↔ cleartext retention. `0` means entries never auto-expire — they live until you `DELETE` them or the process restarts (in-memory backend) / are evicted. Set e.g. `30m` to bound retention. |
| `ANONDE_STORE_TTL` | `0` (no expiry) | anonymized-document retention. Same `0` = no auto-expiry semantics as above. |
| `MAX_CONTENT_BYTES` | 10 MiB | request body cap. `0` turns the cap off, and then nothing bounds the memory one request can take. |
| `ANONDE_ADDR` | `:8080` | listen address; `$VARS` in it are expanded. Wins over `PORT`. |
| `PORT` | unset | listen on `:PORT` when `ANONDE_ADDR` is unset. |
| `STORE_BACKEND` | `memory` | `memory`, or `bbolt` for a vault and store that survive restarts, at `$ANONDE_DATA_DIR/anonde.db` (else `anonde.db` in the working directory). Any other value stops the server. |
| `ANONDE_VAULT_KEY` | unset | base64 of a 32-byte key. With `bbolt`, records written while the key is set are sealed with AES-256-GCM; unset, they are stored in plaintext and the server logs a warning. Records written before the key was set stay plaintext until they expire or are deleted. Keep the same key once set: a sealed record cannot be read without it. |
| `ANONDE_VAULT_CACHE_SIZE` | `10000` | entries in the LRU cache in front of the `bbolt` vault; `0` turns it off. |

### Persistent data directory

Both shipped images set `ANONDE_DATA_DIR=/var/lib/anonde` and
declare it as a Docker `VOLUME`. Everything anonde persists on disk
lives under that one path:

| File | Purpose |
|---|---|
| `/var/lib/anonde/install_id` | telemetry install ID; stable across restarts |
| `/var/lib/anonde/anonde.db` | bbolt vault DB (only when `STORE_BACKEND=bbolt`) |

For durability across `docker rm`, mount a named volume to the same
path: `-v anonde-data:/var/lib/anonde`. The `docker-compose.yml`
already does this per profile. Without a named volume Docker creates
an anonymous volume that survives `stop`/`start` but not `rm`.

Override knobs:

| Var | Effect |
|---|---|
| `ANONDE_DATA_DIR` | the anchor; both the install_id and the bbolt DB live under it |
| `XDG_DATA_HOME` | telemetry-only fallback; when set without `ANONDE_DATA_DIR`, install_id lands at `$XDG_DATA_HOME/anonde/install_id` |

Library users and bare-binary deployments see no behaviour change —
without the anchor, install_id falls back to
`$XDG_DATA_HOME/anonde/install_id` (or `~/.local/share/anonde/install_id`)
and bbolt to CWD-relative `anonde.db`, as before.

## Kubernetes (Helm)

The chart in [`deploy/helm/anonde`](../deploy/helm/anonde/README.md) runs
either image as one Deployment behind a ClusterIP Service:

```bash
helm install anonde ./deploy/helm/anonde                  # patterns-only
helm install anonde ./deploy/helm/anonde --set variant=ner
```

Unless you set `resources` yourself, it derives the pod's memory request,
limit and `GOMEMLIMIT` from the concurrency cap, body cap and pool size,
using the measured factors above. It also wires the health probes, an
optional bbolt volume, the metrics Service and `recognizersConfig` (which
needs an image newer than 0.2.0). The chart README covers every value.
Each pod has its own vault, so a reveal has to reach the pod that minted
the token; with more than one replica the Service defaults to
`sessionAffinity: ClientIP`, which Kubernetes keeps for at most 86400
seconds of client inactivity.

`make helm-lint` runs `helm lint` and `helm template` on the chart with
its defaults and with each `ci/*.yaml` values file, then renders eight
value sets the chart must refuse and checks that each fails with its own
error message. Without `helm` it prints
`helm-lint: SKIPPED: 'helm' is not installed ...` and exits 0; it never
installs helm. `HELM=/path/to/helm make helm-lint` picks another binary.

## PDF + OCR

There are two PDF surfaces, both backed by the same
`internal/content` primitives:

1. **`content_format: "pdf"` on `POST /v1/anonymizations`:** base64
   PDF in, tokenised text + vault out. Reversible via the standard
   `/reveal` endpoint. Always available; doesn't need
   `ANONDE_PDF_ENABLED`.
2. **`POST /v1/anonymizations/pdf`:** raw PDF body in, redacted PDF
   body out, with the original retained for
   `GET /v1/anonymizations/{id}/reveal-pdf`. Opt-in via
   `ANONDE_PDF_ENABLED=1` because it shells out to `pdftoppm` +
   `tesseract` and (optionally) loads a vision model. Returns
   `501 Not Implemented` when the env var isn't set.

Both extract the PDF text layer via `ledongthuc/pdf` first. When the
layer is empty or shorter than `ANONDE_OCR_TEXT_FLOOR` bytes (default
64), i.e. an image-only scan with no text layer, anonde transparently
rasterises each page with `pdftoppm` and OCRs it with `tesseract`,
then feeds the joined text into the normal analyzer pipeline. Pure
shell-out: no CGO, no Go dependencies.

The `anonde-ner` image installs
`poppler-utils` + `tesseract-ocr` with the
`eng+deu+fra+spa+ita+ron` language packs, so OCR is on by default
there. The patterns-only image (`anonde`) does not bundle them; the
OCR helper is a no-op when `pdftoppm` / `tesseract` aren't on `PATH`,
so behaviour for non-scanned PDFs is preserved and the image stays
~12 MB. To enable OCR on a custom image, install both binaries plus
the language packs you need; nothing else changes in the server.

### `POST /v1/anonymizations/pdf` shape

- Request: raw `application/pdf` body. (Earlier ad-hoc handler also
  accepted `multipart/form-data` with a `file` field; that was dropped
  when the endpoint moved into the proto-defined `AnonymizePDF` RPC so
  the gRPC / Connect / REST surfaces share one canonical shape. Wrap
  the file in a raw POST body to keep wire-compat.) Tenant via the
  `X-Anonde-Tenant: <id>` header (preferred) or `?tenantId=<id>` query
  (the same convention as `DELETE /v1/anonymizations/{id}?tenantId=…`).
- Response: `application/pdf` body (the redacted PDF) plus these response
  headers:
  - `X-Anonde-Id`: the minted anonymization id (`anon_<hex>`), needed
    for `/reveal-pdf` and `DELETE /v1/anonymizations/{id}`.
  - `X-Anonde-Tenant`: echo of the resolved tenant.
  - `X-Anonde-Entities`: total redacted span count.
  - `X-Anonde-Entity-Types`: number of distinct entity types found.
  - `X-Anonde-Entity-Count`: repeated header, one `TYPE=N` per
    detected entity type (e.g. `PERSON=4`, `EMAIL_ADDRESS=2`).

`GET /v1/anonymizations/{id}/reveal-pdf` takes the same tenant
header / query and returns the original PDF bytes. Subject to the same
`ANONDE_STORE_TTL` as text anonymizations: 404 once expired (only if a
non-zero TTL is set) or deleted.

### Env vars

| Var | Default | What |
|---|---|---|
| `ANONDE_PDF_ENABLED` | unset | Set to `1` to mount the PDF endpoint pair AND eagerly load the YOLOS signature detector (~500 MB resident). When unset the routes return `501` with a hint pointing at this var. The signature model is always loaded when PDF is enabled; there is no per-deploy way to skip it. |
| `ANONDE_SIGNATURE_MODEL_PATH` | _(baked path in NER image)_ | Override path to the signature ONNX. The `anonde-ner` image bakes one at `/models/signature/yolos-base-signature-${SIGNATURE_QUANT}.onnx`. |
| `SIGNATURE_QUANT` | `fp32` | Build arg for `Dockerfile.anonde-ner` selecting the signature ONNX precision baked into the image. `fp32` (the default and the published image, recommended), `fp16` or `int8` (a smaller model file and image; `int8` has measurably worse signature recall, more missed signatures). |
| `SIGNATURE_THRESHOLD` | `0.20` | YOLOS confidence floor. Lower = more aggressive coverage (catches faint logos / stamps the default would miss), higher = fewer false positives. `0.18` is the lowest safe value before the model starts firing on dense text blocks. The default was lowered from the model-published `0.25` to `0.20` after a live test against scanned poprire / real-estate / insurance forms surfaced missed heraldic logos. |
| `ANONDE_OCR_ENABLED` | _(unset → on if both binaries present)_ | Set to `false` / `0` / `off` to disable the OCR fallback even when the binaries are installed. |
| `ANONDE_OCR_LANGS` | `eng+deu+fra+spa+ita+ron` | Tesseract language string. Restrict to known-corpus languages (e.g. `eng` alone) for faster OCR; each loaded model costs ~30–50 MB RAM. |
| `ANONDE_OCR_DPI` | `300` | Rasterisation DPI passed to `pdftoppm -r`. Drop to `200` for faster OCR on clean scans; raise to `400+` for low-quality photographs of documents. |
| `ANONDE_OCR_TEXT_FLOOR` | `64` | Byte threshold below which the text-layer extraction is treated as empty and OCR fires. Small floor catches PDFs whose text layer holds only stray whitespace / single-line metadata. |
| `ANONDE_OCR_TIMEOUT` | `5m` | Per-document backstop for the `pdftoppm` / `tesseract` subprocesses, applied only when the request context carries no deadline of its own. Go duration (`90s`, `10m`); `0` / `off` / `none` disables the backstop. OCR subprocesses always stop when the request is cancelled. |

Tesseract page-segmentation mode is fixed at PSM 3 (fully automatic);
this preserves table-row reading order on multi-column scans like
government forms, which PSM 6 ("single block") loses.

### Per-request PDF knobs

Every knob the (retired) `anonymize-pdf` CLI exposed binds from URL
query parameters on `POST /v1/anonymizations/pdf`. The request body is
the raw PDF (`Content-Type: application/pdf`); the tenant comes from
the `X-Anonde-Tenant` header or `?tenant=<id>`.

| Query param | Default | What |
|---|---|---|
| `mode` | `visual` | `visual` draws black boxes over each PII span on the original page rasters. `text` emits a re-rendered text PDF with `#` substitutions. |
| `operator` | `mask` | In `text` mode, the anonymizer operator: `mask` (`#`s) or `redact` (`<REDACTED>`). |
| `mask_char` | `#` | Character used by the `mask` operator. |
| `ocr_langs` | _(empty → server `ANONDE_OCR_LANGS`)_ | Tesseract languages, plus-separated. URL-encode as `eng%2Bdeu`. |
| `entities` | _(empty → all)_ | Repeated; detector allow-list, e.g. `entities=PERSON&entities=LOCATION`. |
| `allow_list` / `deny_list` | _(empty)_ | Repeated; the request allow and deny lists, as `options.allow_list` / `options.deny_list` on `/v1/anonymizations` ([QUICKSTART.md](QUICKSTART.md#8-allow-and-deny-lists)), applied to the text the PDF yields. |
| `score_threshold` + `score_threshold_set` | analyzer default | Set both to override the boot-time score floor. `score_threshold_set` lets the wire format distinguish "field absent" from "field present and 0". |
| `disable_ner` | `false` | Skip NER recognizers in the analyzer pipeline for this request. |
| `dpi` | `200` | Visual-mode rasterisation DPI. |
| `box_padding` | `2` | Pixels of padding around each PII box in visual mode (covers OCR baseline jitter). |
| `disable_visual_heuristic` | `false` | Visual mode: turn off the ink-density heuristic. Inverted polarity so the zero value keeps the heuristic on. |

The YOLOS signature detector is not a per-request toggle; it's loaded
at boot whenever `ANONDE_PDF_ENABLED=1`. To run without it, leave PDF
disabled entirely.

## CI

`.github/workflows/bench.yml` runs on every push to `main` and every PR whose changes touch `analyzer/**`, `bench/**`, `cmd/anonde/**`, or the build chain:

1. Builds the default (no-CGO) target.
2. Builds the `-tags ner` target with CGO.
3. Runs the Go unit-test suite.
4. Runs `make corpus-openmed && make corpus-synth_clinical`: patterns + GLiNER + GLiNER-py sidecar across two German corpora.
5. Renders `bench/REPORT_MATRIX.md` and uploads it (+ `results_matrix.csv` + per-cell findings JSONLs) as workflow artifacts.
6. **Guard rail**: fails the job if either GLiNER cell produced 0 NER-attributable findings (caught a real silent-fallback bug the first time it landed).

The headline is rendered into the GitHub Actions job summary, so PR reviewers see numbers without downloading artifacts.

Local dev installs the bench Python deps via:

```bash
pip install -r bench/requirements.txt
```

The Presidio cell needs `presidio-analyzer + spacy + en_core_web_lg` separately (~700 MB; not in `requirements.txt` to keep CI fast):

```bash
pip install presidio-analyzer spacy
python -m spacy download en_core_web_lg
```
