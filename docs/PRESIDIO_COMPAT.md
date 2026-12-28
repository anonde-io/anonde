# Presidio-compatible REST API

anonde serves the REST API of Presidio's analyzer and anonymizer
services under `/presidio/`, on the same port as the rest of the API.
A client written for Presidio (an LLM gateway guardrail, a data
pipeline, a script) can point both of its base URLs at
`http://<anonde-host>:8080/presidio/` and keep its requests unchanged.

The surface is **stateless**: it stores nothing, writes nothing to the
vault and mints no tokens. Reversibility works the Presidio way, with
`encrypt` on `/anonymize` and `decrypt` on `/deanonymize` under a key
the caller holds. For anonde's own reversible flow (vault, tokens,
`reveal`), use the `/v1/anonymizations` API instead.

It is always on: there is no switch to turn it off. It shares the `/v1/` body cap (`MAX_CONTENT_BYTES`)
and the server's concurrency limit. Like the rest of the API it has no
authentication of its own, so keep it on a private network.

- [Routes](#routes)
- [Offsets](#offsets)
- [POST /analyze](#post-analyze)
- [POST /anonymize](#post-anonymize)
- [POST /deanonymize](#post-deanonymize)
- [Entity names](#entity-names)
- [Errors](#errors)
- [Differences from Presidio](#differences-from-presidio)
- [What was tested against Presidio](#what-was-tested-against-presidio)
- [Example: LiteLLM's Presidio guardrail](#example-litellms-presidio-guardrail)

## Routes

| Route | Presidio service | Answer |
|---|---|---|
| `POST /presidio/analyze` | analyzer | list of results (a list of lists for a batch) |
| `GET /presidio/recognizers?language=` | analyzer | recognizer names |
| `GET /presidio/supportedentities?language=` | analyzer | entity types |
| `GET /presidio/health` | both | `200` text once the server is ready, `503` JSON while it starts |
| `POST /presidio/anonymize` | anonymizer | `{"text", "items"}` |
| `POST /presidio/deanonymize` | anonymizer | `{"text", "items"}` |
| `GET /presidio/anonymizers` | anonymizer | `["encrypt","hash","keep","mask","redact","replace"]` |
| `GET /presidio/deanonymizers` | anonymizer | `["decrypt","deanonymize_keep"]` |

Every error, including an unknown path (`404`) and a wrong method
(`405`, with an `Allow` header), is JSON: `{"error": "<message>"}`.

Try it:

```bash
docker run --rm -p 8081:8080 ghcr.io/anonde-io/anonde:latest

curl -s localhost:8081/presidio/analyze -H 'Content-Type: application/json' \
  -d '{"text": "Mail jane@example.com, Tel +49 30 1234567", "language": "en"}'

curl -s localhost:8081/presidio/anonymize -H 'Content-Type: application/json' -d '{
  "text": "Mail jane@example.com",
  "analyzer_results": [{"start": 5, "end": 21, "score": 1.0, "entity_type": "EMAIL_ADDRESS"}],
  "anonymizers": {"DEFAULT": {"type": "mask", "masking_char": "*", "chars_to_mask": 4, "from_end": true}}
}'
```

## Offsets

`start` and `end` are **Unicode code point** indexes, as in Presidio
(Python string indexes), in both directions: `/analyze` answers them,
`/anonymize` and `/deanonymize` read and answer them. In
`Grüße von Müller`, `Müller` is `[10, 16)`, although it starts at
byte 12. anonde works in UTF-8 bytes internally and converts at the
edge. If an internal span ever starts or ends inside a multi-byte
character, the answer is widened to cover the whole character, never
narrowed.

A code point is not always one visible character: `👍🏽` is two code
points (the emoji and its skin-tone modifier), exactly as in Python.

## POST /analyze

### Request fields

| Field | Status | Notes |
|---|---|---|
| `text` | honoured | A string, or an array of strings (answered with an array of result lists, one per text). Missing or empty: `400`. |
| `language` | honoured | Required. Case-insensitive; a region subtag is dropped (`en-US` runs as `en`). Runs anonde's recognizers for that language plus the language-independent ones (email, IBAN, credit card, …). |
| `entities` | honoured | Case-insensitive. Presidio names with an anonde equivalent are translated, and results come back under the name you asked for, spelled as you sent it, see [Entity names](#entity-names). If no recognizer serves any of the names: `400`, as in Presidio. |
| `score_threshold` | honoured | Default: the server's default threshold, `0.3`. Send `0` to get every finding. |
| `return_decision_process` | honoured | Adds `analysis_explanation` (see below). |
| `ad_hoc_recognizers` | honoured | See [Ad-hoc recognizers](#ad-hoc-recognizers). |
| `context` | honoured | Extra context words for this request, as in Presidio: a finding is boosted when one of its recognizer's context keywords is a substring of one of these words. See [Context words](#context-words). |
| `allow_list` | honoured | Findings whose text is on the list are dropped, before overlapping findings are resolved, so dropping one never takes text another finding had covered with it. |
| `allow_list_match` | honoured | `exact` (default) or `regex`. Anything else: `400`. `exact` is anonde's own allow-list rule: the finding's text, trimmed of surrounding white space, equals a term, **ignoring case** (Presidio's is case-sensitive). `regex`: the terms are joined with `\|` and searched anywhere in the finding's text, the original text as it appears in the request, with Presidio's regex semantics (see [Regular expressions](#regular-expressions)). |
| `regex_flags` | honoured | Flags for `allow_list_match: regex`, Presidio's numeric values, default `26` (IGNORECASE, MULTILINE, DOTALL). Validated even when no regex allow list uses them. |
| `correlation_id` | logged | Written to the server log next to anonde's request id when a request fails. Not echoed in the response. |
| `trace`, any other key | ignored | As in Presidio. |

Detection runs as on `/v1/`: zero-width characters are removed and
full-width forms folded before the recognizers run, and the pattern
recognizers read a no-break space between digits as a space, unless the
server sets `ANONDE_TEXT_NORMALIZATION=off`
([DEPLOYMENT.md](DEPLOYMENT.md#detection-both-variants)); offsets always
point into the text you sent.

### Response

Each result is
`{"analysis_explanation", "end", "entity_type", "recognition_metadata", "score", "start"}`.

- `analysis_explanation` is `null` unless `return_decision_process` is
  true. Then it carries `recognizer`, `original_score`, `score`,
  `textual_explanation`, `score_context_improvement` and
  `supportive_context_word`; for ad-hoc recognizers also `pattern_name`,
  `pattern` and `regex_flags`. anonde's own recognizers do not report
  which internal pattern matched (`pattern_name` and `pattern` are
  `null`).
- `recognition_metadata` is `{"recognizer_name": "<name>"}` on every
  result. Presidio's REST server strips this field; anonde keeps it so
  a caller can tell which recognizer fired. Presidio's anonymizer and
  anonde's `/anonymize` both ignore it, so `/analyze` output can be
  passed to either unchanged.
- Overlapping findings are resolved with anonde's conflict rules (the
  same as `/v1/`, see
  [ARCHITECTURE.md](ARCHITECTURE.md#conflict-resolution-the-non-obvious-part)):
  where findings of different types overlap, one result labels the
  shared text. Presidio's analyzer only removes duplicates of the same
  type, so it can return two results for one span. The part of a losing
  finding outside the winner is still returned, as a result of the
  loser's type and score (a `UUID` or `GEO_COORDINATES` result only
  keeps text no other result covers). When such a part comes from an
  overlap with an ad-hoc result, or from the second run described below,
  and `return_decision_process` is true, its `textual_explanation` ends
  with `the part not covered by an overlapping result that took
  precedence`. Resolving a conflict
  never leaves text uncovered that either finding covered, except a
  leftover part with nothing to hide: among anonde's own findings, as on
  `/v1/`, a part with no letter or digit and at most one other visible
  character (a lone space, line break or punctuation mark); where an ad-hoc result overlaps another result, or
  after the second run described below, only a part that is all white
  space, so a part of punctuation is kept.
- `entity_type` is the name the request asked for in `entities` (an
  alias such as `DE_TAX_ID` or `UK_POSTCODE`, see
  [Entity names](#entity-names)), otherwise anonde's name.
- Filtering by `entities` or by a regex allow list never costs a
  requested finding: if a finding the filter removes had won a conflict
  against one the request wants, anonde runs its recognizers a second
  time without resolving conflicts and keeps every finding that passes,
  so the requested one comes back whole. (That second run only happens
  when a filter removed something.)

### Ad-hoc recognizers

Each entry of `ad_hoc_recognizers` is a Presidio `PatternRecognizer`
object:

| Field | Notes |
|---|---|
| `supported_entity` | Required. `supported_entities` is accepted instead; as in Presidio only its first entry is used, and sending both is `400`. |
| `patterns` | `[{"name", "regex", "score"}]`, all three required, `score` in `[0, 1]`. |
| `deny_list` | Terms matched as whole words, case-insensitively by default. |
| `deny_list_score` | Default `1.0`. |
| `context` | Context words that boost this recognizer's findings. |
| `name` | Default `PatternRecognizer`. Shown as `recognition_metadata.recognizer_name`. |
| `supported_language` | Default `en`. The recognizer runs only for requests in that language. |
| `global_regex_flags` | Default `26`, as in Presidio. |
| `version`, `country_code` | Accepted and ignored. |

`patterns` or `deny_list` (or both) must be present. Any other key is
`400` (Presidio rejects unknown keys too). A recognizer whose entity is
not in the request's `entities` list is skipped, as in Presidio.

Scoring follows Presidio: a match scores its pattern's score; a context
word among the five words before the match (or in the request's
`context`) raises it by `0.35`, to at least `0.4` and at most `1.0`.
Matches that score `0` are dropped. Ad-hoc findings then go through the
score threshold and the allow list, and are merged with anonde's own
findings (see [Response](#response)). An ad-hoc recognizer never gets
the preference anonde gives its NER model, whatever its `name`.

`deny_list` matches exactly what Presidio's deny-list regex matches:
whole words, with Python's Unicode word characters, Python's case
folding and the request's flags, at the same offsets (see
[What was tested](#what-was-tested-against-presidio)).

### Regular expressions

`patterns`, `deny_list` and the regex allow list are written for
Python's `regex` module, which Presidio compiles them with. anonde runs
them on Go's RE2 engine with a matcher of its own that keeps Python's
meaning where RE2's would differ:

- `\w`, `\d`, `\s` (and `\W`, `\D`, `\S`) are Python's Unicode classes
  (`\w` is letters, marks, decimal digits, letter numbers, connector
  punctuation, Join_Control and Other_Alphabetic); with the ASCII flag
  (`128`) they are ASCII-only, as in Python. `\b` and `\B` use the same
  word characters.
- Case-insensitive matching (IGNORECASE, on by default) pairs the
  letters Python pairs, not RE2's: the Turkish `i`/`İ` and `I`/`ı`
  (`istanbul` matches `İSTANBUL`), Python's handling of sets
  (`[^ı]` excludes `I` but not `i`), and with the ASCII flag only ASCII
  letters fold (the Kelvin sign is not `k`).
- `{,n}` means `{0,n}`, `{,}` means `{0,}` and counts may have leading
  zeros (`{01,03}`); `\Z` is the end of the text; `\uXXXX` and
  `\UXXXXXXXX` are code points; a `]` first in a set and a `[` inside one
  are literal characters; inline flags `(?i)`, `(?m)`, `(?s)` and scoped
  `(?i:…)` / `(?-i:…)` last to the end of their group, as in Python.
- Matches are found left to right, leftmost first, without overlaps,
  and empty matches are skipped, as Presidio's `finditer` loop does.

Where an exact match is not possible:

- `$` without MULTILINE: Python matches it at the end and before a final
  newline, which RE2 cannot tell apart from any newline. In `patterns`
  and `deny_list` anonde matches it before every newline (finding more);
  in the regex allow list only at the very end (allowing less), so a
  finding that ends in a newline is kept where Presidio would allow it.
- Unicode properties (`\p{…}`) under IGNORECASE: Python's `regex` module
  reads `\p{Lu}` on its own as "any cased letter" and inside a set (or
  where its optimiser merges one, as in `x*?\p{Lu}`) as "a character
  one of whose cases is uppercase". anonde matches either, which adds a
  few characters such as `ΐ` and `ﬆ`; a match can then start earlier
  than Python's and end in a different place. `\P{Lu}`, `\P{Ll}`,
  `\P{Lt}` and negated sets holding `\p{Lu}`, `\p{Ll}` or `\p{Lt}` are
  refused under IGNORECASE: there the two readings are far apart. With
  the ASCII flag every `\p{…}` is refused (Python narrows most
  properties to ASCII then, but not all).
- Characters newer than Go's Unicode tables (Unicode 15.0; the `regex`
  module tested is on 16.0) are neither word characters nor cased in
  anonde, where Python may treat them as either.
- A repetition whose body can match the empty string (`(?:a?\S*)+`) can
  split a run into matches at different places than Python's
  backtracking engine does, for example one match of two characters
  where Python finds two of one. In the randomized comparisons below
  this never left a character unmatched that Python matched.

Syntax RE2 cannot run is refused with `400` and a message naming the
field, never skipped: lookarounds (`(?=`, `(?<=`, …), backreferences,
atomic groups, possessive quantifiers, fuzzy constraints (`{e<=1}`),
conditionals, `(?#…)` comments,
POSIX classes (`[[:alpha:]]`), `\Q…\E`, `\N{…}`, `\X`, `\K`, inline
flags other than `i`, `m` and `s`. Flags: IGNORECASE (2), MULTILINE (8),
DOTALL (16), UNICODE (32), ASCII (128) and VERSION0 (8192) are
accepted; VERBOSE (64), UNICODE with ASCII, and any other value are
`400`.

### Limits

Per request: 50 ad-hoc recognizers, 50 patterns each, 4096 bytes per
regex, 5000 terms per deny list or allow list, 512 bytes per term, 64
KiB of regex source in all (patterns, deny-list terms and regex
allow-list terms together), 100,000 compiled instructions per regex
(counted repetition such as `(?:a?){1000}` grows a short pattern), 200
context words of at most 100 bytes, 50,000 ad-hoc matches, and 30
seconds for the work the request adds: ad-hoc recognizers, context
words, the regex allow list and merging findings. The time is checked
as the work goes, across every regex call of the request, and a client
that disconnects stops it. Past any limit the answer is `400` with the
limit in the message, never a partial result.

### Context words

For ad-hoc recognizers, the request's `context` words count as if they
preceded every match, as in Presidio. For anonde's own findings a
request context word raises a finding's score by `0.35` (at most
`1.0`) when one of its recognizer's context keywords is a substring of
the word, unless anonde's own context rule (a keyword within 80
characters on either side) already raised it. anonde applies the score
threshold before this, so request context raises the scores of findings
above the threshold; it does not bring back one below it.

## POST /anonymize

| Field | Notes |
|---|---|
| `text` | The text. Missing means `""`, as in Presidio. |
| `analyzer_results` | Required. Each needs `start`, `end`, `entity_type` and `score`; other keys are ignored. |
| `anonymizers` | Map of entity type (or `DEFAULT`) to operator config. Without a `DEFAULT`, anything not configured is replaced with `<ENTITY_TYPE>`. |

Operators:

| `type` | Parameters | Output |
|---|---|---|
| `replace` | `new_value` | `new_value`; `<ENTITY_TYPE>` when missing or empty |
| `redact` | none | `""` |
| `keep` | none | the original text |
| `mask` | `masking_char` (one character), `chars_to_mask`, `from_end` | the text with up to `chars_to_mask` characters replaced, from the end when `from_end` is true. `from_end` defaults to false; Presidio requires it. |
| `hash` | `hash_type` (`sha256` default, `sha512`), `salt` | hex digest of the UTF-8 text followed by the UTF-8 salt. A `salt` must be at least 16 bytes. Without one, a random 32-byte salt is drawn for every entity, as in Presidio, so equal values do not hash equal. |
| `encrypt` | `key` (16, 24 or 32 bytes as UTF-8) | AES-CBC, PKCS7 padding, random 16-byte IV, URL-safe base64 of IV and ciphertext. Byte-compatible with Presidio: either side decrypts the other's output. |

`custom` is `400` (anonde does not run caller-supplied code); an unknown
operator is `422`. All operator configs are validated before any text
is touched, including configs no result uses.

A `UUID` result gets its operator like any other result. The native
`/v1/anonymizations` keeps UUIDs in the text by default
([OPERATORS.md](OPERATORS.md#uuids-are-detect-only-on-the-server)); here
the caller's `anonymizers` decide, as in Presidio (use `keep` for the
same effect).

Overlapping results are handled with Presidio's default strategy: same
type overlaps are merged, results inside a larger one are dropped, two
results of the same type separated only by spaces are joined, and
overlapping results of different types are both applied with the
shared text replaced once, so no fragment of either is left in the
clear. `items` lists what was replaced, with offsets into the new text,
in Presidio's order (last span first).

## POST /deanonymize

| Field | Notes |
|---|---|
| `text` | The anonymized text. |
| `anonymizer_results` | The `items` from `/anonymize` (`start`, `end`, `entity_type`). |
| `deanonymizers` | Map of entity type (or `DEFAULT`) to `{"type": "decrypt", "key": …}` or `{"type": "deanonymize_keep"}`. |

`decrypt` reads ciphertexts from Presidio and from anonde, in either
base64 alphabet. Every result needs a deanonymizer, by its own type or
`DEFAULT`.

## Entity names

anonde's entity names already match Presidio's for most types
(`PERSON`, `EMAIL_ADDRESS`, `PHONE_NUMBER`, `IBAN_CODE`, `CREDIT_CARD`,
`US_SSN`, `UK_NHS`, …). Where they differ, `entities` on `/analyze`
accepts either name, and an operator configured under the Presidio name
on `/anonymize` applies to the anonde type:

| Presidio | anonde |
|---|---|
| `UK_POSTCODE`, `CA_POSTAL_CODE`, `DE_PLZ` | `POSTAL_CODE` |
| `DE_TAX_ID` | `DE_STEUER_ID` |

Results carry the name the request asked for: with `"entities":
["DE_TAX_ID"]`, a Steuer-ID comes back as `DE_TAX_ID`. A type asked for
under two names (`DE_PLZ` and `UK_POSTCODE`) is returned once under
each, in the order of `entities`. Without `entities`, results carry
anonde's names. On `/anonymize`, an operator under an anonde type's own
name wins over an alias; if several aliases of one type are configured
(`UK_POSTCODE` and `CA_POSTAL_CODE` for `POSTAL_CODE`), the choice would
be arbitrary, so `DEFAULT` applies instead. `/supportedentities` lists
anonde's names.

The country recognizers use Presidio's names directly (`UK_PASSPORT`,
`ABA_ROUTING_NUMBER`, `SE_PERSONNUMMER`, `ZA_ID_NUMBER`, …; the full
list is in
[RECOGNIZERS.md](RECOGNIZERS.md#country-and-generic-recognizers-added-for-presidio-parity)),
so they need no alias. Three recognizers emit anonde's generic types instead: UK and
Canadian postcodes are `POSTAL_CODE` (covered by the aliases above), and
South African phone numbers are `PHONE_NUMBER`. Presidio's
`ZA_MOBILE_NUMBER` and `ZA_TELEPHONE_NUMBER` have no alias: `entities`
with only those names returns no result, so ask for `PHONE_NUMBER`.

## Errors

| Status | When |
|---|---|
| `400` | Body is not a JSON object; on `/analyze` also missing `text` or `language`, an invalid field, an invalid ad-hoc recognizer, regex or allow list, or a request past one of the [limits](#limits); `custom` operator |
| `404` / `405` | Unknown path / wrong method |
| `413` | Body over `MAX_CONTENT_BYTES` |
| `422` | Invalid anonymizer input: missing `analyzer_results`, a result out of range, a bad operator parameter, a wrong key, a ciphertext that does not decrypt |
| `500` | The analyzer failed (for example a model error). The message points at the server log; the request is never answered with an empty, "clean" result. |
| `503` | The server is still starting, no analyzer is configured, or the request was cancelled (client disconnect, server shutdown) before `/analyze` finished |

Messages for anonymizer input errors are Presidio's own wording.

## Differences from Presidio

Everything above that says "as in Presidio" behaves the same. The
deliberate differences:

- **Status codes.** `/analyze` answers `400` for invalid input where
  Presidio answers `500`. A ciphertext that does not decrypt, or a
  result with no deanonymizer, is `422` with the reason; Presidio
  answers `500 Internal server error`.
- **Default `score_threshold`** is the server's default, `0.3`;
  Presidio's is `0`.
- **Conflict resolution on `/analyze`**: one result labels each
  overlapping stretch, and the parts of a loser outside the winner are
  kept under the loser's type, by the same rules as on `/v1/` (see
  [Response](#response) for the leftover parts that are dropped).
- **IDs inside a URL or e-mail address**: a result from a recognizer
  that drops an ID failing its checksum (such as `CA_SIN`,
  `DE_HEALTH_INSURANCE` or `ZA_ID_NUMBER`) over part of a `URL` or
  `EMAIL_ADDRESS` result wins whatever the scores, and the rest of the
  link comes back as `URL` or `EMAIL_ADDRESS` results; Presidio returns
  the ID and the whole link as two overlapping results. Other results in
  a link, ad-hoc ones included, are resolved as any overlap is, in most
  cases by score. See
  [ARCHITECTURE.md](ARCHITECTURE.md#conflict-resolution-the-non-obvious-part).
- **Exact allow list** ignores case and surrounding white space;
  Presidio's is case-sensitive, so anonde drops a few findings Presidio
  would keep (`JANE@EXAMPLE.COM` when `jane@example.com` is allowed).
- **`recognition_metadata`** is returned; Presidio's REST server strips it.
- **Regex engine**: Python's syntax and meaning on RE2, with the
  supersets and refusals listed under
  [Regular expressions](#regular-expressions).
- **Context words**: no lemmatisation and no stop-word removal (anonde
  has no spaCy; words are runs of Python word characters). Presidio's
  formula is used for ad-hoc recognizers; anonde's own findings use
  anonde's context rule (see [Context words](#context-words)).
- **Languages**: any language code is accepted; anonde runs what it has
  for that language plus its language-independent recognizers.
  Presidio refuses a language it has no NLP model for.
- **`mask`**: `from_end` is optional (default false).
- **Operator configs** are all validated up front, also ones no result
  uses.
- **Not offered**: the `custom` operator, `surrogate_ahds`, and
  Presidio's image redactor and structured-data services.

## What was tested against Presidio

The anonymizer side was checked against real Presidio code, the analyzer
side against Presidio's source and regex semantics:

- `internal/api/presidiocompat/testdata/presidio_vectors.json` was
  generated by running `presidio-anonymizer` 2.2.366 (with the anonymizer
  engine from `data-privacy-stack/presidio` main, which sorts results
  before the whitespace merge) in a throwaway virtualenv. IVs and random
  salts were replaced by a fixed byte stream so the output is
  reproducible. The generator block in the file records the versions.
- `TestEncrypt_ByteForByteWithPresidio`: anonde's ciphertexts equal
  Presidio's, byte for byte, for 128, 192 and 256-bit keys and ASCII,
  German, Chinese, emoji, Turkish and empty plaintexts.
- `TestDecrypt_PresidioCiphertexts`: anonde decrypts ciphertexts Presidio
  produced with real random IVs. The `/deanonymize` example from
  Presidio's API docs is one of the REST goldens below.
- `TestHash_ByteForByteWithPresidio`: salted and random-salt SHA-256 and
  SHA-512 digests equal Presidio's.
- `TestREST_GoldensFromPresidio`: every request in the file was answered
  by Presidio's own Flask app (`app.py` of 2.2.366); anonde's status and
  body match for each, including multibyte offsets, the operator
  matrix, overlap handling and Presidio's error messages. The three
  documented status differences above are the only exceptions.
- `TestDenyList_MatchesPresidioRegex`: deny-list matches equal the spans
  of Presidio's deny-list regex, built the way `PatternRecognizer` builds
  it and run with Python's `regex` module (Unicode word boundaries, `ẞ`,
  `ſ`, the Kelvin sign, the Turkish i, Greek final sigma, `²` and `①`
  next to a word, zero-width joiners, the ASCII flag).
- `TestPatterns_MatchPython`: ad-hoc patterns find the spans
  `regex.finditer` finds for the same pattern, flags and text (Unicode
  `\w` `\b` `\d` `\s`, `{,n}`, `\Z`, `\u` escapes, the Turkish i in
  literals and sets, negated sets, empty matches, a literal `]`).
- `TestPyClasses_MatchPython` and `TestPyAllCases_MatchPython`: anonde's
  `\w`, `\s`, `\d` (plain and ASCII) and its case pairs equal the
  `regex` module's, code point by code point, for every code point Go's
  Unicode tables know (`testdata/python_classes.json`, generated with
  `regex` 2026.12.19).
- `TestAnalyze_PresidioDocsRequestWorksUnchanged`: the "Enhanced
  Request" example from Presidio's API docs (ad-hoc ZIP recognizer with
  context, `trace`, `correlation_id`) is accepted unchanged and scored
  as Presidio scores it.
- By hand, against a running anonde server: anonde's `encrypt` output
  (real random IVs) decrypted by Presidio's `DeanonymizeEngine`,
  Presidio's `encrypt` output decrypted by anonde's `/deanonymize`, and
  `/analyze` output fed to Presidio's `AnonymizerEngine`, all
  round-tripping the original text. Also by hand: randomly generated
  patterns, deny lists and texts (Turkish, Greek, German and ligature
  letters, digits from other scripts, zero-width joiners, all supported
  flag combinations) sent to `/presidio/analyze` and compared with the
  `regex` module's matches; the only differences found are the
  property supersets and the empty-body repetitions described under
  [Regular expressions](#regular-expressions).

Not tested: a running `presidio-analyzer` service. `/analyze` was built
from Presidio's source code and API spec; its findings come from
anonde's recognizers, so they differ from Presidio's by design.

## Example: LiteLLM's Presidio guardrail

LiteLLM's proxy has a `presidio` guardrail that calls `/analyze` and
`/anonymize` on two base URLs. Point both at anonde (checked against
LiteLLM's `litellm/proxy/guardrails/guardrail_hooks/presidio.py`, which
appends `analyze` and `anonymize` to the base URLs, December 2026):

```yaml
# litellm config.yaml
guardrails:
  - guardrail_name: "pii-mask"
    litellm_params:
      guardrail: presidio
      mode: "pre_call"
      presidio_language: "de"
```

```bash
export PRESIDIO_ANALYZER_API_BASE="http://anonde:8080/presidio/"
export PRESIDIO_ANONYMIZER_API_BASE="http://anonde:8080/presidio/"
```

The two URLs can also be set per guardrail as `presidio_analyzer_api_base`
and `presidio_anonymizer_api_base` under `litellm_params`. LiteLLM sends
`entities` from its `pii_entities_config` and the guardrail's
`presidio_ad_hoc_recognizers` file as `ad_hoc_recognizers`; both work
unchanged, and results come back under the entity names in
`pii_entities_config`, so its per-entity `MASK` / `BLOCK` actions apply
to aliases such as `UK_POSTCODE` too. Run the NER image (`ghcr.io/anonde-io/anonde-ner`) when names
must be caught: the patterns-only image finds structured identifiers
(emails, phone numbers, IBANs, IDs), not names.
