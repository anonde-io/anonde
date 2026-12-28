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

0. Strip ANSI escapes, then **normalize** the text: remove zero-width characters (U+200B, U+2060, U+FEFF, the soft hyphen, …) and fold full-width letters and digits, and full-width symbols inside identifiers, to ASCII. An e-mail split by a zero-width space or an IBAN typed with a full-width input method then matches the ordinary patterns. Pattern recognizers also read a no-break space (U+00A0, U+202F) between two digits as a space, so `046 454 286` grouped with no-break spaces matches an ID pattern; NER reads the text without that rule, since any change to its input can move model scores elsewhere in the text. There is no NFKC; the rules are in [`analyzer/normalize.go`](../analyzer/normalize.go). `AnalysisConfig.DisableTextNormalization` turns it off; on the server, `ANONDE_TEXT_NORMALIZATION=off` turns it off for every surface that analyzes text ([DEPLOYMENT.md](DEPLOYMENT.md#detection-both-variants)).
1. Keep the recognizers for the request's language and entity set; drop NER ones under `DisableNER`.
2. Run them concurrently on the normalized text (pattern recognizers with the no-break space rule); pattern findings map back to the normalized text.
3. Raise scores for context words, drop allow-listed findings, add `AnalysisConfig.DenyList` findings (hits that overlap or touch, of one term or several, joined into one span; a term also on the allow list is not searched), apply the score threshold.
4. Resolve overlaps (next section).
5. Map every offset back through normalization and ANSI stripping to the caller's bytes.

When normalization changed the text, the pattern recognizers also run on the un-normalized text, and a **shadow pass** puts those findings (plus the NER findings, mapped back) through steps 3 and 4 as if normalization did not exist. Anything the shadow result covers that the main result does not is added back. As in conflict resolution, a `UUID` or `GEO_COORDINATES` finding does not count as coverage: a kept one gives way to the shadow findings under it, and one from the shadow pass only gets back bytes that no other finding covers. Normalization can therefore only add coverage, never remove it.

## Directory layout

```
anonde/
├── analyzer/                  # recognizer registry + parallel dispatch
│   ├── analyzer.go            # AnalyzerEngine.Analyze: normalize → filter → dispatch → conflict resolve
│   ├── normalize.go           # zero-width / full-width normalization + offset map
│   ├── result.go              # RecognizerResult + RemoveConflicts (NER-preference rule)
│   └── recognizers/           # 127 pattern + GLiNER NER recognizers
│       ├── *Recognizer.go     # per-region pattern recognizers
│       ├── parity_*.go        # shared engines of the Presidio-parity country recognizers
│       └── ner_gliner.go      # `-tags ner`: GLiNER (open-set NER) via yalue/onnxruntime_go
├── anonymizer/                # apply operators to detected spans
│   ├── anonymizer.go          # MergeAdjacentSameType + dispatch to operators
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

For structured types (IBAN, PHONE_NUMBER, DATE_TIME, EMAIL_ADDRESS, …) the score-only rule still applies; regex+checksum precision matters more than NER context there. Four exceptions keep the NER preference from costing precision or coverage:

- A finding from a recognizer that drops a candidate whose checksum or validator fails (the national IDs with a check digit such as `DE_STEUER_ID`, `UK_NHS` or `AU_TFN`; the list is `validatedStructuredRecognizers`) beats an NER span of an NER-preferred type that it fully contains. It also beats a `URL` or `EMAIL_ADDRESS` finding that it overlaps without covering, whatever the scores: the ID keeps its own type and the rest of the link comes back as `URL` or `EMAIL_ADDRESS` findings (below), so a link left as is never shows it and an operator for the ID touches only the ID. In the rest of its span such a link still beats what it would have beaten as a kept finding, such as a lower-scoring NER finding on the domain. Every other finding in a link (a phone number, a date, an ID without such a check, a custom or deny-list match) is decided by the rules above, so it takes bytes from the link only where it scores higher. The IBAN and credit card recognizers are not on the list, because they still report a candidate that fails its check.
- A postal code, street or address finding beats an NER span inside it, so `43566 Bochum` is not cut down to `Bochum`.
- `UUID` and `GEO_COORDINATES` findings never displace another finding, whatever the score threshold.
- A `CRYPTO` match inside a wider `URL` or `SECRET` span wins, so the address keeps its label; the rest of that span comes back as findings of its own type (below).

**Coverage never shrinks.** Losing a conflict decides the label, not whether the text is redacted: every stretch of a loser that no kept finding covers comes back as a finding of its own, with the loser's type, score and recognizer. Where several losers cover a stretch, the strongest takes it (higher score, then longer span, validated-structured, entity type, recognizer name), and consecutive stretches of one loser are joined. Inside a losing `URL` or `EMAIL_ADDRESS` finding that a validated ID beats, the ID ranks first, so the link never takes the bytes of an ID that lost to a third finding; outside the link the ID ranks as usual. A `UUID` or `GEO_COORDINATES` finding always ranks last here, and a kept one does not count as coverage, so it only keeps bytes that no other finding covers. The output covers exactly the bytes the input findings covered, and no two output findings overlap.

The engine, the anonymizer and `anonde-scan` call the text-aware variant, `RemoveConflictsInText`, which drops a returned stretch that holds no letter or digit and at most one other visible character (a lone space, line break or `.`), so such a stretch is not replaced by a token of its own and a line break left between two findings stays in the text. A stretch that holds one keeps its white space, except white space at its edge that holds a line break, which stays in the text. (Separately, as before, the anonymizer joins two findings of the same type that only ASCII white space separates, line breaks included, into one token: `MergeAdjacentSameType`.) `RemoveConflicts` itself cannot see the text and returns every stretch. A finding that the allow list or the score threshold removed earlier is never brought back.

**Ties are deterministic.** Findings are ordered by start, then higher score, then longer span, then validated-structured first, then entity type, then recognizer name (a stable sort), so the output does not depend on the order in which recognizers finished.

See [`analyzer/result.go`](../analyzer/result.go), `shouldReplace`.

## Presidio-compatible API

The server also mounts a Presidio-compatible REST API under `/presidio/` (`/presidio/analyze`, `/presidio/anonymize`, `/presidio/deanonymize`, …) on the same port as `/v1/`, behind the same body cap and concurrency limit. It is stateless: it runs the same analyzer engine but never touches the vault or the document store, and it speaks Presidio's request and response format (code-point offsets, Presidio's operators and error messages). Code lives in [`internal/api/presidiocompat/`](../internal/api/presidiocompat/); the contract and the known differences are in [PRESIDIO_COMPAT.md](PRESIDIO_COMPAT.md).

## Per-recognizer error visibility

A pattern recognizer that returns an error or panics is logged (`analyzer: pattern recognizer error (tolerated)`) and the request keeps the other recognizers' findings; it fails only if every recognizer failed. `anonde-scan` instead reports such a file as not fully scanned (exit 3). An NER recognizer that fails makes the request fail (`analyzer: NER recognizer failed (failing closed)`), so a broken NER backend can't pass for patterns-only. CI also asserts that NER cells produce a non-zero number of NER-attributable findings (see [DEPLOYMENT.md](DEPLOYMENT.md#ci)).

## In-memory vault

The anonde server ships an in-memory vault (token ↔ cleartext) with configurable TTL; no DB required for ephemeral workloads. TTLs and the request-size cap are env-tunable; see [DEPLOYMENT.md](DEPLOYMENT.md#env-vars).
