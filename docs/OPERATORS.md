# Anonymization operators

Operators decide what to do with each detected span. `anonymizer.AnonymizerConfig`
is a struct; its `Operators` map keys on entity type (use `"*"` for a catch-all
default). The `anonymizer.Config(...)` helper builds a config from just an
operator map.

```go
anon := anonde.DefaultAnonymizerEngine()
out, _ := anon.Anonymize(text, results, anonymizer.Config(anonymizer.OperatorMap{
    "*":             &operators.Replace{},
    "EMAIL_ADDRESS": &operators.Mask{MaskingChar: "*", CharsToMask: 4, FromEnd: true},
    "CREDIT_CARD":   &operators.Synthesize{Consistent: true},
}))
```

## Replace

```go
&operators.Replace{NewValue: "<EMAIL>"}   // → <EMAIL>
&operators.Replace{}                       // → <EMAIL_ADDRESS> (entity type as tag)
```

## Redact / Mask / Hash / Encrypt

```go
&operators.Redact{}
&operators.Mask{MaskingChar: "*", CharsToMask: 4, FromEnd: true}   // +1-800-555-****
&operators.Hash{HashType: operators.HashSHA256}
&operators.Encrypt{Key: "32-byte-aes-key-……………………………"}            // AES-GCM, base64 nonce+ct
operators.Decrypt(value, key)                                       // reversible
```

## Hash with a salt

Without a salt, `Hash` returns the plain digest of the text. That digest is
reversible by brute force whenever the input space is small: anyone who sees
the unsalted SHA-256 of a phone number, a date of birth, a postal code or a
national ID can hash every candidate value and look the digest up. Hashing
alone is not anonymization for such values.

Set `Salt` to a secret, per-deployment value, kept away from the hashed
output (a salt stored next to the data does not stop that attack):

```go
h := &operators.Hash{HashType: operators.HashSHA256, Salt: []byte(os.Getenv("HASH_SALT"))}
if err := h.Validate(); err != nil { // fail at startup, not on the first request
    log.Fatal(err)
}
```

- The digest is `hex(H(text || salt))`, the construction Presidio's hash
  operator uses with a caller-supplied salt, so both return the same digest
  for the same text, salt and hash type.
- The same salt always gives the same digest, so values stay joinable
  across documents and runs.
- A nil `Salt` keeps the unsalted output, byte for byte as before. A
  non-nil `Salt` shorter than `operators.MinHashSaltBytes` (16 bytes) is
  rejected, an empty one included, so a salt read from an unset environment
  variable fails loudly instead of silently hashing unsalted.
- `Validate()` reports an unknown `HashType` or a short salt; call it when
  you build the operator.
- `operators.Hash` now holds a slice, so `Hash` values can no longer be
  compared with `==`. Compare pointers, or the fields.

The Presidio-compatible endpoint (`POST /presidio/anonymize`) follows
Presidio instead: its `hash` operator without a `salt` draws a random salt
per entity, so equal values do not hash equal. See
[PRESIDIO_COMPAT.md](PRESIDIO_COMPAT.md#post-anonymize).

## Synthesize: structurally-valid fake data

Replaces PII with realistic fakes that pass the same checksums as the original (Luhn for cards, MOD-97 for IBAN, valid SSN area codes, same IP class, etc.). The result looks real but contains no actual personal information. Useful for staging environments, test fixtures, demo videos.

```go
&operators.Synthesize{}                                         // random per call
&operators.Synthesize{Consistent: true}                         // globally deterministic: same input → same fake
&operators.Synthesize{Consistent: true, DocumentScoped: true}   // per-document aliasing; call .Reset()
```

## Keep: detect but don't anonymize

`Keep` records the span — it stays in the detection results and on any leak list —
but leaves its text **verbatim**: no replacement, no reverse-map/vault entry. Use
it for types that are worth surfacing yet harmful to rewrite: URLs and timestamps
corrupt downstream LLM prompts when tokenized, and generic IDs flood a reversible
vault with low-value entries.

Assign it per type via the operator map, or — equivalently and more concisely —
list the types in `DetectOnlyTypes`:

```go
anon.Anonymize(text, results, anonymizer.AnonymizerConfig{
    Operators:       anonymizer.OperatorMap{"*": &operators.Replace{}, "URL": &operators.Keep{}},
    DetectOnlyTypes: map[string]bool{"DATE_TIME": true, "ID": true},
})
```

## AllowList: never rewrite known-safe surfaces

`AllowList` is keyed on the span's trimmed, lower-cased **surface** (not type): any
detected span whose text matches is left verbatim — like `Keep`, but selected by
value. Use it for known-safe terms (your own company / product names) that
recognizers keep flagging.

```go
anon.Anonymize(text, results, anonymizer.AnonymizerConfig{
    Operators: anonymizer.OperatorMap{"*": &operators.Replace{}},
    AllowList: map[string]bool{"acme corp": true}, // keys must be pre-lowercased + trimmed
})
```

`DetectOnlyTypes` and `AllowList` only suppress the **rewrite** — detection still
happens, so the span stays visible to the caller and on any leak dashboard. To go
the other way and force-flag arbitrary terms (even ones the recognizers miss), add
a deny-list recognizer to the analyzer: `recognizers.NewDenyListRecognizer(terms,
"CUSTOM")` emits a finding (score 1.0) for every occurrence of each term.

### Allow lists: anonymizer, analyzer, and request

Three allow lists exist, at two different stages:

| Where | Stage | Effect |
|---|---|---|
| `anonymizer.AnonymizerConfig.AllowList` (Go library) | rewrite | The span is still detected and returned; only its text is left verbatim. |
| `analyzer.AnalysisConfig.AllowList` (Go library) | detection | The finding is dropped before conflicts are resolved; it is not returned. |
| `options.allow_list` on the HTTP API (`/v1/anonymizations`, `/v1/synthesize`, `/v1/analyses`) and `allow_list` on `POST /v1/anonymizations/pdf` | detection | As `AnalysisConfig.AllowList`: the finding is not in `findings`, gets no token and stays verbatim. |

The request lists match a finding whose text, trimmed of surrounding white
space, equals a term, ignoring case. A request `deny_list` is the opposite:
every occurrence of a term becomes a finding of type `DENY_LIST`, matched as
a case-insensitive substring. A term in both lists is not redacted. Each
list takes at most 256 entries of at most 256 bytes. A request whose deny
terms produce more than 100,000 findings is rejected, so no match is ever
left in clear; overlapping occurrences of a term count once (`aa` in a long
run of `a` is one finding), occurrences that only touch count separately. Examples are in
[QUICKSTART.md](QUICKSTART.md#8-allow-and-deny-lists).

The Go library's `analyzer.AnalysisConfig.DenyList` matches the same way
(every case-insensitive occurrence, overlapping ones included) and reports
`DENY_LIST` findings at score 1.0. Hits that overlap or touch, of one
term or of several, come back as one finding over their union, so the
covered bytes are the same. The hits of one term are joined while the
text is scanned, so a term's memory grows with its separate spans, not
with its hits (`aa` in a long run of `a` takes one entry); the spans of
different terms are joined after every term is scanned. It has no hit limit,
because a limit would leave the hits past it in clear. The allow list runs
first: a term that is also on `AnalysisConfig.AllowList` is not searched
(a term in both lists is not redacted, as on the server), and a deny-list
finding is never dropped by the allow list.

## UUIDs are detect-only on the server

On `POST /v1/anonymizations` and `POST /v1/synthesize`, a `UUID` finding
is listed in `findings` but its text stays verbatim: no token, no fake,
no vault entry. The OpenAI-compatible proxy, `POST /v1/chat/completions`,
anonymizes prompts the same way, so it forwards UUIDs to the provider
verbatim, and it has no request option to change that. Logs and JSON payloads often carry thousands of request
and object IDs, and tokenizing each one would fill the vault with
low-value entries.

Two request options of `/v1/anonymizations` and `/v1/synthesize` redact
UUIDs after all:

- **`entities` names `UUID`** (in any case): every UUID in the request is
  tokenized on `/v1/anonymizations` and replaced on `/v1/synthesize`, like
  any other finding. `entities` limits detection to the types it lists,
  so list every type you want redacted, e.g.
  `"entities": ["PERSON", "EMAIL_ADDRESS", "UUID"]`; with
  `"entities": ["UUID"]` alone, a name or an e-mail address stays in
  clear.
- **A `deny_list` term lies inside a UUID**: that UUID is redacted. Other
  UUIDs in the same document stay verbatim, and a deny term outside every
  UUID leaves them all detect-only.

The rule belongs to `/v1/anonymizations`, `/v1/synthesize` and the proxy
only:

- `POST /v1/anonymizations/pdf` redacts UUIDs like any other finding.
- `POST /presidio/anonymize` applies the operators the caller sends, as
  Presidio does; it is stateless, so there is no vault to protect.
- `POST /v1/analyses` and `POST /presidio/analyze` report UUIDs.

In the Go library, `DefaultAnalyzerEngine()` detects UUIDs and the
anonymizer gives them whatever operator the map assigns (with
`"*": &operators.Replace{}`, a UUID becomes `<UUID>`); the detect-only rule
lives in the server, not in the library. `DetectOnlyTypes:
map[string]bool{"UUID": true}` keeps UUIDs verbatim in your own code.

## Reversibility

Replace, Mask, and Hash are one-way. Encrypt is reversible with the key. Synthesize is reversible only when paired with the anonde server's vault; anonde stores the original cleartext keyed by the minted token (`<PERSON_T1_000001>` style), separate from the operator's output shape. See [QUICKSTART.md](QUICKSTART.md) for the round-trip flow.
