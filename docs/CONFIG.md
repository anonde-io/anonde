# Recognizer config file

Add your own recognizers and turn built-in ones off with one YAML file,
without writing Go or rebuilding the image. Point
`ANONDE_RECOGNIZERS_CONFIG` at the file; the server reads it once at
boot, for every `ANALYZER_BACKEND` (`patterns`, `gliner`, `gliner-flat`).

- [Quick start with Docker](#quick-start-with-docker)
- [Schema reference](#schema-reference)
- [How matching works](#how-matching-works)
- [Turning built-in recognizers off](#turning-built-in-recognizers-off)
- [Validation and boot behaviour](#validation-and-boot-behaviour)
- [Differences from Presidio's recognizer YAML](#differences-from-presidios-recognizer-yaml)
- [Using it from Go](#using-it-from-go)

Two annotated files live in [`examples/config/`](../examples/config/).

## Quick start with Docker

Write the file:

```bash
mkdir -p anonde-config
cat > anonde-config/recognizers.yaml <<'EOF'
version: 1
recognizers:
  - name: Acme employee ID
    supported_entity: EMPLOYEE_ID
    supported_language: "*"
    patterns:
      - name: employee id
        regex: '\bEMP-\d{6}\b'
        score: 0.9
EOF
```

Mount it read-only and point the variable at it. The same flags work for
the NER image (`ghcr.io/anonde-io/anonde-ner:latest`):

```bash
docker run --rm -p 8081:8080 \
  -v "$PWD/anonde-config:/etc/anonde/recognizers:ro" \
  -e ANONDE_RECOGNIZERS_CONFIG=/etc/anonde/recognizers/recognizers.yaml \
  ghcr.io/anonde-io/anonde:latest
```

The boot log says what was applied:

```text
recognizers config /etc/anonde/recognizers/recognizers.yaml: added 1 custom recognizer(s) ["Acme employee ID"], disabled 0 built-in(s) []
```

Your entity type is now detected and tokenized like any built-in one:

```bash
curl -sS -X POST http://localhost:8081/v1/anonymizations \
  -H "Content-Type: application/json" \
  -d '{"tenant_id":"demo","content":"Badge EMP-123456 was used at gate 4."}'
```

```json
{"tenant_id":"demo", "id":"anon_6241d48d7c244add", "anonymized_content":"Badge <EMPLOYEE_ID_DEMO_000001> was used at gate 4.", "detected_entity_size":1, "findings":[{"start":6, "end":16, "score":0.9, "entity_type":"EMPLOYEE_ID", "recognizer_name":"Acme employee ID"}], "tokens":[{"token":"<EMPLOYEE_ID_DEMO_000001>", "entity_type":"EMPLOYEE_ID", "start":6, "end":16}]}
```

The file is read at boot only. To change it, edit the file and restart
the container.

**Docker Compose:** add the same volume and variable to the service:

```yaml
    volumes:
      - ./anonde-config:/etc/anonde/recognizers:ro
    environment:
      ANONDE_RECOGNIZERS_CONFIG: /etc/anonde/recognizers/recognizers.yaml
```

**Kubernetes:** the Helm chart in `deploy/helm/anonde` has a
`recognizersConfig` value that writes the file to a ConfigMap, mounts it
at `/etc/anonde/recognizers` and sets the variable. Images up to 0.2.0
do not read the variable, so set `image.tag` to a newer release; the
chart refuses to render with an older tag
([chart README](../deploy/helm/anonde/README.md#custom-recognizers)).

**anonde-scan:** `anonde-scan --config anonde-config/recognizers.yaml`
applies the same file to an offline scan of files or stdin, with the
same validation ([CLI.md](CLI.md)).

## Schema reference

A complete file using every key (the `disable` entry is commented out;
see [Turning built-in recognizers off](#turning-built-in-recognizers-off)):

```yaml
version: 1

recognizers:
  - name: Acme employee ID
    type: custom
    supported_entity: EMPLOYEE_ID
    supported_language: "*"
    patterns:
      - name: employee id
        regex: '\bEMP-\d{6}\b'
        score: 0.9
      - name: badge number (weak)
        regex: '\bBDG\d{4}\b'
        score: 0.2
    context: [employee, badge, personnel]

  - name: Project codenames
    supported_entity: PROJECT_CODENAME
    supported_languages: [en, de]
    deny_list: [Bluebird, Nordlicht]
    deny_list_score: 0.6

# Uncomment to turn username detection off:
# disable:
#   - UsernameRecognizer
```

### Top level

| Key | Required | What |
|---|---|---|
| `version` | yes | Schema version. Must be `1`. |
| `recognizers` | no | List of custom recognizers (below). |
| `disable` | no | List of built-in recognizer names to turn off. See [Turning built-in recognizers off](#turning-built-in-recognizers-off). |

A file with only `version: 1` is valid and changes nothing.

### A recognizer

| Key | Required | What |
|---|---|---|
| `name` | yes | Unique name. It appears as `recognizer_name` on every finding. It may not be the name of a built-in recognizer, and may not end in `NERRecognizer` or start with `GLiNER` (the engine treats those names as NER models). Built-in names end in `Recognizer` and new ones arrive with upgrades, and a clash stops the server at boot: give yours a name in your own style, e.g. `Acme employee ID`, not `EmployeeIDRecognizer`. |
| `type` | no | Only `custom` is accepted (Presidio files sometimes carry it). |
| `supported_entity` | yes | The entity type the recognizer emits, e.g. `EMPLOYEE_ID`. Upper-case letters, digits and underscores, starting with a letter, at most 64 characters. It becomes part of the token: `<EMPLOYEE_ID_DEMO_000001>`. You can also emit a built-in type such as `PHONE_NUMBER`. |
| `supported_language` | one of the two | The language the recognizer runs for: a two-letter lower-case ISO 639-1 code (`en`, `de`, ...), or `"*"` for every language. Quote the star: a bare `*` is YAML alias syntax. See [Languages](#languages). |
| `supported_languages` | one of the two | A list of language codes instead, e.g. `[en, de]`. Plain codes only. |
| `patterns` | one of `patterns` / `deny_list` | Regex patterns (below). |
| `deny_list` | one of `patterns` / `deny_list` | Terms that are always flagged, e.g. internal codenames. |
| `deny_list_score` | no | Score of a deny-list hit. Default `1.0`. Only valid with a `deny_list`. |
| `context` | no | Words that raise the score of a nearby finding (see [Scores](#scores-threshold-and-context)). |

### A pattern

| Key | Required | What |
|---|---|---|
| `name` | yes | A label for the pattern. Required, as in Presidio; it does not change matching. |
| `regex` | yes | A Go RE2 regular expression. See [Regexes](#regexes). |
| `score` | yes | Confidence of a match: greater than 0, at most 1. |

## How matching works

### Regexes

- Syntax is [Go RE2](https://github.com/google/re2/wiki/Syntax). RE2 has
  no lookahead or lookbehind (`(?=`, `(?<=`, ...) and no backreferences
  (`\1`). `\d`, `\w` and `\b` are ASCII-only. Use `\z` for end of text.
- Every regex runs with Presidio's default flags: case-insensitive,
  multi-line (`^` and `$` match at line breaks) and dot matches newline.
  Switch a flag off inside the regex: `(?-i)\bAB\d{3}\b` is
  case-sensitive.
- A regex that matches the empty string (e.g. `\d*`) is rejected.
  Zero-length matches of other regexes (e.g. a lone `\b`) are ignored.
- Write regexes in single quotes in YAML (`'\bEMP-\d{6}\b'`), so
  backslashes are kept as written. In double quotes, every backslash has
  to be doubled (`"\\bEMP-\\d{6}\\b"`).

### Languages

A recognizer runs for a request whose language is one of its
`supported_language(s)`, or for every request with `"*"`. A request sets
its language with `"options": {"language": "fr"}`. A request without one
is auto-detected as `de` or `en` only, and text the detector cannot
place (short snippets, for example) is treated as `en`. So a recognizer
for any language but `en` can miss requests that do not send a
language. Use `"*"` for identifiers that should be found whatever the
language.

### Scores, threshold and context

- A request drops findings scoring below its score threshold. The
  default is `0.3`; a request sets its own with
  `"options": {"score_threshold": 0.2, "score_threshold_set": true}`.
- A context word within 80 characters before or after a finding adds
  `0.35` to its score (capped at `1.0`). Context words match whole
  words, case-insensitive. So a weak pattern (score `0.2`) only counts
  when a context word is near.
- Context words apply per entity type, not per recognizer: your context
  words also boost built-in findings of the same type, and built-in
  context words boost your findings.
- At boot the server warns about any custom recognizer with a score
  below `0.3` and no context words, since its findings are dropped
  unless a request lowers the threshold.

### Deny lists

A deny-list term matches case-insensitively, as a whole word on each side
where the term starts or ends with an ASCII letter, digit or underscore:
`Acme` does not match inside `Acmecorp`. On a side where the term starts
or ends with anything else, there is no word boundary: `Dr.` and `@acme`
match next to any character, and so do terms with non-ASCII letters at
the edge (`Öl` matches inside `Erdöl`). These are the rules of the Go
library's `recognizers.NewDenyListRecognizer`.

Each term is a separate scan of the text. Lists of tens to a few
hundred terms cost little; a list of many thousands of terms slows
every request.

### Overlapping findings

When a custom finding overlaps another finding, the higher score decides
which type labels the shared text. For `PERSON`, `ORGANIZATION`,
`LOCATION`, `AGE`, `PROFESSION` and `NRP`, an NER finding of the same
type wins over a pattern finding, unless the pattern span strictly
contains it. A custom finding over part of a `URL` or `EMAIL_ADDRESS`
finding wins whatever the scores, unless its type is one of those six.
The full rules are in
[ARCHITECTURE.md](ARCHITECTURE.md#conflict-resolution-the-non-obvious-part).

Losing a conflict never un-redacts text. The part of the losing finding
that the winner does not cover stays a finding, with the loser's type
and score; only parts without a letter or digit and with at most one
other visible character (a lone separator, space or line break) are
dropped. Two examples:

- `deny_list: [Bluebird]` at any score on the URL
  `https://bluebird.example.org/patients/4711`: `bluebird` is reported
  under your type, and the rest of the URL stays redacted as `URL`, in
  two pieces (`https://` and `.example.org/patients/4711`).
- A deny list of first names with `supported_entity: PERSON` at `1.0`:
  in "Die Patientin Anna Schulz wurde aufgenommen." `Anna` comes back as
  your finding and ` Schulz` (with its leading space) as the rest of the
  built-in `PERSON` finding.

What a high custom score can change is the label: the shared text is
reported, and tokenized, under the winner's type, so one wider finding
can come back as several. Run sample text from your own
traffic through `POST /v1/analyses` (detection only, nothing stored) and
check `findings` before you rely on a custom recognizer. `anonde-scan
--config` runs the same check on files offline ([CLI.md](CLI.md)).

Custom recognizers are pattern recognizers: the per-request
`disable_ner` option does not skip them.

### Metrics and telemetry

The local Prometheus metrics (`METRICS_BIND`) label custom findings with
your entity type and recognizer name, and the gauge
`anonde_config_recognizers` reports how many recognizers the file added
(0 without a file). The anonymous telemetry heartbeat (see
[`TELEMETRY.md`](TELEMETRY.md)) counts custom findings under the single
type `CUSTOM`, even when a custom recognizer emits a built-in type such
as `PHONE_NUMBER`: your type and recognizer names never leave the host.

## Turning built-in recognizers off

List built-in names under `disable`; they are case-sensitive. Most are
in [`RECOGNIZERS.md`](RECOGNIZERS.md). The complete list for your server
is in the boot error for a name it does not know, which also suggests
the closest name.

```yaml
disable:
  - UsernameRecognizer
  - SocialHandleRecognizer
```

A disabled recognizer detects nothing. Only turn one off for a type you
do not treat as PII, or one that misfires on your traffic.

The NER recognizers (`GLiNERRecognizer`, `GLiNERPool`, ...) cannot be
disabled here: set `ANALYZER_BACKEND=patterns` to run without NER, or
send `"options": {"disable_ner": true}` per request.

To replace a built-in, disable it and add a custom recognizer with a new
name.

## Validation and boot behaviour

The server checks the whole file at boot and refuses to start if
anything is wrong. It never boots with part of a file applied. It
rejects:

- a file that is empty, not valid YAML, or holds more than one YAML
  document;
- a missing `version`, or any version other than `1`;
- any key the schema does not list, at any level, and any value of the
  wrong type;
- a recognizer without a name, a duplicate name, the name of a built-in
  recognizer, or a reserved name;
- a `type` other than `custom`;
- a missing or malformed `supported_entity`;
- a missing language, both language keys at once, a language code that
  is not two lower-case letters, a duplicate code, or `"*"` next to other
  codes;
- a recognizer with neither `patterns` nor `deny_list`;
- a pattern without a name, regex or score; a regex RE2 cannot compile
  or one that matches the empty string;
- a score outside (0, 1];
- an empty context word or deny-list term; `deny_list_score` without a
  `deny_list`;
- an empty list item (`- ` or `- null`) anywhere;
- an empty or duplicate `disable` entry, a name no recognizer has, or an
  NER recognizer;
- a missing, unreadable or over-16-MiB file.

Every problem is reported at once, with its file and, where known, its
line and column:

```text
ANONDE_RECOGNIZERS_CONFIG: recognizer config bad.yaml is invalid (3 problems):
	bad.yaml:4:23: recognizers[0].supported_entity: "employee_id" is not a valid entity type: use upper-case letters, digits and underscores, starting with a letter (at most 64 characters), e.g. EMPLOYEE_ID
	bad.yaml:8:16: recognizers[0].patterns[0].regex: invalid regex: invalid named capture (Go's RE2 syntax has no lookahead or lookbehind; match the surrounding text or use \b instead)
	bad.yaml:9:16: recognizers[0].patterns[0].score: 90 is out of range; a score must be greater than 0 and at most 1
```

Checks against the running server's recognizers (the `disable` names and
name clashes) run after the file itself is valid, so a second boot can
report those.

The boot log and errors never print deny-list terms or regexes.

## Differences from Presidio's recognizer YAML

The fields follow Presidio's ad-hoc recognizer YAML, so most custom
recognizer files port with small edits:

| Presidio | anonde version 1 |
|---|---|
| no `version` key | `version: 1` required |
| `supported_language` defaults to `en` | `supported_language` (or `supported_languages`) required; `"*"` means every language |
| `supported_languages` as `{language, context}` mappings | plain codes only; put context words under `context` |
| `supported_entities` | one `supported_entity` per recognizer |
| `type: predefined`, `class_name`, `enabled`, `country_code` | not accepted; built-ins are on unless listed under `disable` |
| Python `regex` module syntax | Go RE2 syntax (no lookaround, no backreferences) |
| `global_regex_flags` (default case-insensitive, multi-line, dot-all) | not configurable; the same default flags always apply |
| pattern score in [0, 1] | score in (0, 1] |
| deny-list term needs a non-word character on both sides | whole-word only on sides where the term starts or ends with a word character |
| context words looked up per recognizer, in the lemmas of the 5 words before a finding | context words looked up per entity type, as whole words within 80 characters before or after a finding |
| unknown keys inside a recognizer are ignored | unknown keys are rejected at every level |

Not in version 1: file-wide allow and deny lists, and tuning of the
context boost (window and boost size).

## Using it from Go

The loader is the public package `github.com/anonde-io/anonde/config`:

```go
engine := anonde.DefaultAnalyzerEngine()

cfg, err := config.LoadRecognizers("/etc/anonde/recognizers/recognizers.yaml")
if err != nil {
	log.Fatal(err) // *config.Error lists every problem with its line
}
if err := cfg.Apply(engine.Registry); err != nil {
	log.Fatal(err) // unknown disable names, name clashes; registry unchanged
}
```

`config.ParseRecognizers(name, data)` validates a file held in memory.
`cfg.Warnings(0.3)` returns the low-score warnings the server logs.
