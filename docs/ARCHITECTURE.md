# Architecture

## Pipeline

```
┌─────────┐   ┌──────────────┐   ┌──────────────┐   ┌──────────────┐
│  text   ├──▶│ 127 regex /  ├──▶│  GLiNER NER  ├──▶│  anonymizer  │──▶ tokenised text + vault
│         │   │  checksum    │   │  (PII labels │   │  (6 ops)     │
│         │   │  recognizers │   │  + DE clin.) │   │              │
└─────────┘   └──────────────┘   └──────────────┘   └──────────────┘
                     │                  │                   │
                     ▼                  ▼                   ▼
              ENGLISH/EU IDs       PERSON/ORG/LOC      Replace, Redact,
              IBAN, phone,         AGE, PROFESSION,    Mask, Hash,
              email, SSN,          (multilingual)      Encrypt, Synthesize
              passport, …
```

The detection bias is **recall > precision**: anonde would rather over-tokenise (safe) than miss a PHI span (a leak). The bench tracks this explicitly via the `leak_rate` metric (lower = better).

`AnalyzerEngine.Analyze` ([`analyzer/analyzer.go`](../analyzer/analyzer.go)) runs these steps:

0. Strip ANSI escapes, then **normalize** the text: remove zero-width characters (U+200B, U+2060, U+FEFF, the soft hyphen, …) and fold full-width letters and digits, and full-width symbols inside identifiers, to ASCII. An e-mail split by a zero-width space or an IBAN typed with a full-width input method then matches the ordinary patterns. There is no NFKC; the rules are in [`analyzer/normalize.go`](../analyzer/normalize.go). `AnalysisConfig.DisableTextNormalization` and, on the server, `ANONDE_TEXT_NORMALIZATION=off` turn it off.
1. Keep the recognizers for the request's language and entity set; drop NER ones under `DisableNER`.
2. Run them concurrently on the normalized text.
3. Raise scores for context words, add deny-list findings, drop allow-listed ones, apply the score threshold.
4. Resolve overlaps (next section).
5. Map every offset back through normalization and ANSI stripping to the caller's bytes.

When normalization changed the text, the pattern recognizers also run on the un-normalized text, and a **shadow pass** puts those findings (plus the NER findings, mapped back) through steps 3 and 4 as if normalization did not exist. Anything the shadow result covers that the main result does not is added back. Normalization can therefore only add coverage, never remove it.

## Directory layout

```
anonde/
├── analyzer/                  # recognizer registry + parallel dispatch
│   ├── analyzer.go            # AnalyzerEngine.Analyze: normalize → filter → dispatch → conflict resolve
│   ├── normalize.go           # zero-width / full-width normalization + offset map
│   ├── result.go              # RecognizerResult + RemoveConflicts (NER-preference rule)
│   └── recognizers/           # 127 pattern + GLiNER NER recognizers
│       ├── *Recognizer.go     # per-region pattern recognizers
│       ├── parity_*.go        # region hooks that register the country recognizers
│       └── ner_gliner.go      # `-tags ner`: GLiNER (open-set NER) via yalue/onnxruntime_go
├── anonymizer/                # apply operators to detected spans
│   ├── anonymizer.go          # mergeAdjacentSameType + dispatch to operators
│   └── operators/             # Replace, Redact, Mask, Hash, Encrypt, Synthesize, Keep
├── config/                    # YAML recognizer config (ANONDE_RECOGNIZERS_CONFIG, anonde-scan --config)
├── cmd/anonde/                # HTTP service
├── cmd/anonde-scan/           # offline file scanner for CI (text, JSON, GitHub, SARIF output)
├── internal/api/              # transport (Connect + gRPC + REST gateway)
│   └── presidiocompat/        # Presidio-compatible REST surface under /presidio/
├── deploy/helm/anonde/        # Helm chart (patterns and NER variants)
└── bench/                     # single bench harness
    ├── Makefile               # top-level `make matrix`, `make matrix-de`, `make matrix-en`, …
    ├── corpora/<NAME>/        # per-corpus Makefile + loader + data + gold
    ├── runners/               # one Go runner, three Python sidecars (gliner, openai_pf, presidio)
    ├── probes/                # diagnostic loaders for hugot, gliner
    └── scoring/               # compare.py, render_matrix.py, label_map.yaml
```

## Conflict resolution (the non-obvious part)

When two findings overlap, `RemoveConflicts` decides which one labels the shared text. It keeps the highest-scoring span, **except** when an NER finding and a pattern finding have the same type and it is one where NER is more reliable than heuristic patterns (PERSON, ORGANIZATION, LOCATION, AGE, PROFESSION, NRP). Then the NER finding wins regardless of score, unless the pattern span strictly contains it. Overlaps between different types are decided by score, after the exceptions below.

Why: pattern recognizers like `DEAnomalyRecognizer` produce fixed scores (0.85); GLiNER produces sigmoid floats (0.4–0.85). Without this rule, patterns always won and the NER's contextual judgement was wasted.

For structured types (IBAN, PHONE_NUMBER, DATE_TIME, EMAIL_ADDRESS, …) the score-only rule still applies; regex+checksum precision matters more than NER context there. Three exceptions keep the NER preference from costing precision or coverage:

- A finding from a checksum- or validator-backed recognizer (IBAN, credit card, the national IDs with a check digit, …; the list is `validatedStructuredRecognizers`) beats an NER span it fully contains.
- A postal code, street or address finding beats an NER span inside it, so `43566 Bochum` is not cut down to `Bochum`.
- `UUID` and `GEO_COORDINATES` findings never evict another finding.

**Coverage never shrinks.** Losing a conflict decides the label, not whether the text is redacted: any stretch of the loser that the winner does not cover stays a finding, with the loser's type and score. Stretches without a letter or digit (a lone separator or space) are dropped. A finding that the allow list or the score threshold removed earlier is never brought back.

**Ties are deterministic.** Findings are ordered by start, then higher score, then longer span, then validated-structured first, then entity type, then recognizer name, so the output does not depend on the order in which recognizers finished.

See [`analyzer/result.go`](../analyzer/result.go), `shouldReplace`.

## Presidio-compatible API

The server also mounts a Presidio-compatible REST API under `/presidio/` (`/presidio/analyze`, `/presidio/anonymize`, `/presidio/deanonymize`, …) on the same port as `/v1/`, behind the same body cap and concurrency limit. It is stateless: it runs the same analyzer engine but never touches the vault or the document store, and it speaks Presidio's request and response format (code-point offsets, Presidio's operators and error messages). Code lives in [`internal/api/presidiocompat/`](../internal/api/presidiocompat/); the contract and the known differences are in [PRESIDIO_COMPAT.md](PRESIDIO_COMPAT.md).

## Per-recognizer error visibility

Silent failures in the analyzer pipeline are logged via `analyzer: recognizer error (swallowed)` so a broken NER backend can't masquerade as patterns-only. CI also asserts that NER cells produce a non-zero number of NER-attributable findings (see [DEPLOYMENT.md](DEPLOYMENT.md#ci)).

## In-memory vault

The anonde server ships an in-memory vault (token ↔ cleartext) with configurable TTL; no DB required for ephemeral workloads. TTLs and the request-size cap are env-tunable; see [DEPLOYMENT.md](DEPLOYMENT.md#env-vars).
