# anonde server: local quickstart

Run the HTTP API locally and round-trip a document through
**anonymize → reveal**. Works with plain text and JSON. The server
auto-detects language (German vs English), so the caller never has to
specify it.

API is Stripe-style: `/v1/anonymizations` for create, then
`/v1/anonymizations/{id}/{verb}` for follow-ups. One port serves REST
(grpc-gateway), Connect, and native gRPC.

For PDFs / scanned images and Prometheus metrics, see
[`DEVELOPER_GUIDE.md`](DEVELOPER_GUIDE.md).

## 1. Start the server

```bash
make run            # ANALYZER_BACKEND=patterns ANONDE_ADDR=:8081 go run ./cmd/anonde/
```

- `ANALYZER_BACKEND=patterns`: pattern recognizers only, no NER model
  download. Fastest start. Swap to `make run-ner` for the GLiNER pass
  (requires `-tags ner` + CGO), or `make run-ner-pdf` for the full
  developer suite (NER + PDF endpoint + Prometheus on `:9090`).
- `ANONDE_ADDR=:8081`: HTTP listen address. Defaults to `:8080`.

Health check:

```bash
curl -s http://localhost:8081/v1/health
# {"status":"SERVING"}
```

## 2. Anonymize text

```bash
curl -s -X POST http://localhost:8081/v1/anonymizations \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id":      "demo",
    "id":             "letter-001",
    "content_format": "text",
    "content":        "Patient: Anna Schmidt, geb. 15.03.1985\nKlinik: Universitätsklinikum Heidelberg\nE-Mail: anna.schmidt@klinik.de"
  }'
```

Response (abbreviated):

```json
{
  "tenant_id": "demo",
  "id": "letter-001",
  "anonymized_content":
    "Patient: <PERSON_DEMO_000001>, geb. <DATE_TIME_DEMO_000002>\nKlinik: <ORGANIZATION_DEMO_000003>\nE-Mail: <EMAIL_ADDRESS_DEMO_000004>",
  "detected_entity_size": 4,
  "findings": [ /* per-span: start, end, score, entity_type, recognizer_name */ ],
  "tokens":   [ /* {token, entity_type, start, end} */ ]
}
```

The cleartext is stored in an in-memory vault keyed by token. Save the
`anonymized_content` and ship it to your downstream system; your tenant
keeps the originals.

Notes:
- No `language` field needed; it's auto-detected from the content. Add
  `"options": {"language": "de"}` (or `"en"`) to override.
- `tenant_id` is required. `id` is optional: omit it and the server
  mints `anon_<hex>` and returns it in the response.
- Tokens are namespaced by `(tenant_id, id)`.

## 3. Anonymize JSON

```bash
curl -s -X POST http://localhost:8081/v1/anonymizations \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id":      "demo",
    "id":             "record-002",
    "content_format": "json",
    "content":        "{\"patient\":\"Hans Müller\",\"email\":\"hans@klinik.de\",\"notes\":\"geboren am 22.04.1970 in München\"}"
  }'
```

JSON ingest walks every string leaf, finds entities per-leaf, and
substitutes tokens in place. The shape of the JSON is preserved
verbatim; only string values change.

Response `anonymized_content`:

```json
{"patient":"<PERSON_DEMO_000005>","email":"<EMAIL_ADDRESS_DEMO_000006>","notes":"geboren am <DATE_TIME_DEMO_000007> in <LOCATION_DEMO_000008>"}
```

## 4. Detokenize (lookup tokens → cleartext)

You hold a few tokens from the response and want the originals.
Detokenize requires `actor` + `purpose` for audit. The default policy in
`cmd/anonde/main.go` (`StaticPolicy`) allows everything; in production
you'd swap in your own `PolicyAuthorizer`.

```bash
curl -s -X POST http://localhost:8081/v1/anonymizations/letter-001/detokenize \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id": "demo",
    "actor":     "billing-team",
    "purpose":   "invoice-generation",
    "tokens":    ["<PERSON_DEMO_000001>", "<EMAIL_ADDRESS_DEMO_000004>"]
  }'
```

Response:

```json
{
  "tenant_id": "demo",
  "id": "letter-001",
  "resolved": {
    "<PERSON_DEMO_000001>": "Anna Schmidt",
    "<EMAIL_ADDRESS_DEMO_000004>": "anna.schmidt@klinik.de"
  }
}
```

Tokens not linked to the id you reference are rejected, even if they
exist for another id under the same tenant.

## 5. Reveal (substitute tokens back into content)

You have the anonymized output and want the original document. Reveal
auto-walks the content, replaces tokens with cleartext, and respects
the original format.

### Text

```bash
curl -s -X POST http://localhost:8081/v1/anonymizations/letter-001/reveal \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id":      "demo",
    "actor":          "doctor",
    "purpose":        "clinical-review",
    "content_format": "text",
    "content":        "Patient: <PERSON_DEMO_000001>, geb. <DATE_TIME_DEMO_000002>\nKlinik: <ORGANIZATION_DEMO_000003>\nE-Mail: <EMAIL_ADDRESS_DEMO_000004>"
  }'
```

Returns the original German text with every token replaced under
`deanonymized_content`.

### JSON

```bash
curl -s -X POST http://localhost:8081/v1/anonymizations/record-002/reveal \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id":      "demo",
    "actor":          "doctor",
    "purpose":        "clinical-review",
    "content_format": "json",
    "content":        "{\"patient\":\"<PERSON_DEMO_000005>\",\"email\":\"<EMAIL_ADDRESS_DEMO_000006>\",\"notes\":\"geboren am <DATE_TIME_DEMO_000007> in <LOCATION_DEMO_000008>\"}"
  }'
```

JSON reveal walks the same way ingest did: string leaves only. Object
keys, numbers, booleans, structure all stay untouched.

## 6. Delete

Idempotent. Wipes vault entries + audit lineage for `(tenant_id, id)`.

```bash
curl -s -X DELETE 'http://localhost:8081/v1/anonymizations/letter-001?tenantId=demo'
# {"tokens_deleted":4,"deleted":true}
```

## 7. Detect only (no tokens)

`POST /v1/analyses` runs the same detection as `/v1/anonymizations` and
returns only the findings. Nothing is rewritten, stored or tokenized, so
there is no `tenant_id`.

```bash
curl -s -X POST http://localhost:8081/v1/analyses \
  -H "Content-Type: application/json" \
  -d '{
    "content": "Contact: sarah.chen@acme.example, IBAN DE89 3704 0044 0532 0130 00",
    "options": {"language": "en"}
  }'
```

Response from `make run` (patterns only; an NER build can report more):

```json
{
  "findings": [
    {"start": 9,  "end": 32, "score": 1, "entity_type": "EMAIL_ADDRESS", "recognizer_name": "EmailRecognizer"},
    {"start": 39, "end": 66, "score": 1, "entity_type": "IBAN_CODE",     "recognizer_name": "IBANRecognizer"}
  ],
  "language": "en",
  "content_format": "text"
}
```

`start` and `end` are exact byte offsets into the `content` you sent,
including for `json`, `ndjson` and `logs` content: they are mapped back
through JSON string escapes and ANSI sequences, so slicing your content by
`[start, end)` always covers the detected text. `content_format` accepts
`text`, `json`, `ndjson`, `logs` and `auto`; `pdf` is rejected with HTTP
400 (use `POST /v1/anonymizations/pdf`).

## 8. Allow and deny lists

Per request, `options.allow_list` drops findings you know are not PII (a
fixture e-mail, your company name), and `options.deny_list` redacts terms
no recognizer knows (a project code name):

```bash
curl -s -X POST http://localhost:8081/v1/anonymizations \
  -H "Content-Type: application/json" \
  -d '{
    "tenant_id": "demo",
    "content":   "Mail support@acme.example or jane.roe@example.com about the nordlicht rollout.",
    "options": {
      "allow_list": ["support@acme.example"],
      "deny_list":  ["Nordlicht"]
    }
  }'
```

```text
"anonymized_content": "Mail support@acme.example or <EMAIL_ADDRESS_DEMO_000001> about the <DENY_LIST_DEMO_000002> rollout."
```

(On a fresh server. After the earlier steps the token numbers are higher.)

- An allow-list term matches a finding whose whole text equals the term,
  ignoring case and surrounding white space. The finding is gone from
  `findings`, so the text stays verbatim.
- A deny-list term matches anywhere, ignoring case, inside words too
  (`"ann"` also hits `"Hannover"`), so use distinctive terms. Matches are
  reported as `DENY_LIST` with score 1. A match inside a wider finding
  keeps that finding's type.
- A term on both lists is not redacted.
- Each list takes at most 256 entries of at most 256 bytes, and deny terms
  may produce at most 100,000 findings per request, where overlapping
  occurrences of a term count once; over a limit, the request fails with
  HTTP 400.

The same `options` work on `/v1/synthesize` and `/v1/analyses`. The PDF
endpoint takes them as repeated query parameters
(`?allow_list=ACME%20GmbH&allow_list=...`). Proxies and load balancers
often log query strings, so when the terms themselves are sensitive, call
`AnonymizePDF` over Connect or gRPC instead, where the lists travel in the
request body. How they differ from the Go
library's `AnonymizerConfig.AllowList` is in
[OPERATORS.md](OPERATORS.md#allow-lists-anonymizer-analyzer-and-request).

## 9. List the entity types

```bash
curl -s 'http://localhost:8081/v1/entities?language=de'
```

```text
{"entities":[{"entity_type":"ABA_ROUTING_NUMBER","recognizers":["USABARoutingRecognizer"]},
             {"entity_type":"AGE","recognizers":["DEAgeRecognizer"]}, ...],
 "recognizers":[{"name":"BICRecognizer","supported_entities":["ID"],"supported_languages":["*"]}, ...]}
```

The list is read from the running server's recognizer registry, so it
shows what this build (patterns-only or NER) and its configuration can
detect. `language` keeps the recognizers that run for that language plus
the language-agnostic ones; omit it for all of them. `DENY_LIST` is not
listed, because only a request's deny list emits it.

## End-to-end round-trip

Text round-trip is byte-exact:

```bash
ORIGINAL='Patient: Hans Müller, Klinik: Universitätsklinikum Heidelberg.'

ANON=$(curl -s -X POST http://localhost:8081/v1/anonymizations \
  -H "Content-Type: application/json" \
  -d "{\"tenant_id\":\"demo\",\"id\":\"rt-text\",\"content_format\":\"text\",\"content\":$(jq -Rs . <<<"$ORIGINAL")}" \
  | jq -r '.anonymized_content')

echo "anon:     $ANON"

RESTORED=$(curl -s -X POST http://localhost:8081/v1/anonymizations/rt-text/reveal \
  -H "Content-Type: application/json" \
  -d "{\"tenant_id\":\"demo\",\"actor\":\"tester\",\"purpose\":\"verify\",\"content_format\":\"text\",\"content\":$(jq -Rs . <<<"$ANON")}" \
  | jq -r '.deanonymized_content')

echo "restored: $RESTORED"
[ "$RESTORED" = "$ORIGINAL" ] && echo "match: yes" || echo "match: no"
```

JSON round-trip recovers every cleartext value exactly but may **reorder
object keys** and re-emit whitespace, since Go's `encoding/json` marshals
keys alphabetically. Compare semantically (e.g. `jq -S . a == jq -S . b`)
rather than byte-for-byte. The PHI guarantees still hold: every entity
in every string leaf is detected on ingest and restored on reveal.

## Other content formats

`content_format` accepts `text`, `json`, `ndjson`, `logs`, `pdf`, and
`auto`. NDJSON treats each line as a separate JSON document, logs are
mixed text/JSON (with ANSI stripped), and PDF has its own endpoint.
See [`DEVELOPER_GUIDE.md`](DEVELOPER_GUIDE.md) for the PDF / scanned-image
flow.

## Docker image variants

Two Dockerfiles ship with the repo, pick per workload:

| Image | Built via | Size | Backend | Use when |
|---|---|---|---|---|
| `anonde-smoke:patterns` | `make docker-build` | the published 0.2.0 image is 12.4 MB compressed ([DEPLOYMENT.md](DEPLOYMENT.md)) | patterns-only | German clinical text, structured English fields, no narrative names |
| `anonde-smoke:ner` | `make docker-build-ner` | the published 0.2.0 image is 1.19 GB compressed ([DEPLOYMENT.md](DEPLOYMENT.md)) | GLiNER base + patterns + OCR + YOLOS sig | production default; 11.1% leak rate across 29 gold-annotated corpora; PDF endpoint enabled |

`make docker-run` and `make docker-run-ner` build the image (if needed)
and start the container. The NER container exposes
`/v1/anonymizations/pdf` (which accepts all the legacy CLI knobs as
URL query parameters; see [`DEVELOPER_GUIDE.md`](DEVELOPER_GUIDE.md))
and Prometheus on `:9090`.

The NER image runs offline once built; the ONNX model is baked into
`/models` during build. No HuggingFace Hub calls at runtime.

The server loads the NER model at boot, when it verifies the backend.
With a pool (`GLINER_POOL_SIZE` ≥ 2), set `WARMUP_ON_START=1` so every
instance is loaded before traffic; otherwise the first requests that
reach a cold instance can take 5 to 30 s. Warm calls take about 10 to 100 ms each.

In-memory vault and store are cleared on each restart, so a token
issued under one variant cannot be revealed after switching to the
other.

## Notes

- All ingest data lives in memory. Retention is configurable via the
  `ANONDE_VAULT_TTL` and `ANONDE_STORE_TTL` env vars, both default `0` —
  no auto-expiry, so entries persist until you `DELETE` them or the
  process restarts. Set e.g. `ANONDE_VAULT_TTL=30m` to bound retention.
  The anonde server is designed for a tenant to plug in their own vault
  + store.
- The same cleartext within a single doc gets the same token. The same
  cleartext across docs does NOT, because `mintToken` is per-(tenant, entity)
  with a monotonic counter, not content-addressable.
- Body size cap: `MAX_CONTENT_BYTES` env var, default 10 MiB.
- UUIDs (request and object IDs) are listed in `findings` but left in
  the text, with no token, on `/v1/anonymizations` and `/v1/synthesize`.
  To tokenize them, name `UUID` in `options.entities` together with
  every other type you want redacted: `entities` limits detection to the
  types it lists. See
  [OPERATORS.md](OPERATORS.md#uuids-are-detect-only-on-the-server).
