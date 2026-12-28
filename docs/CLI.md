# anonde-scan: PII scanner for files and CI

`anonde-scan` walks files and directories, runs the anonde patterns engine
over each text file, and reports every PII finding with its file, line and
column. It exits non-zero when it finds PII, so a CI step can fail the
build. It is the anonde counterpart to `presidio-cli`.

- **Pure Go.** It uses `anonde.DefaultAnalyzerEngine()`: pattern
  recognizers only, no NER model, no network, and no CGO needed. Built with
  `CGO_ENABLED=0` it is one static binary.
- **Values stay out of logs.** CI logs are often public, so matched values
  are never printed unless you pass `--show-values`.
- **Four output formats:** plain text, JSON, GitHub Actions annotations and
  SARIF 2.1.0 for GitHub code scanning.

## Install

From a checkout of this repository:

```bash
go build -o anonde-scan ./cmd/anonde-scan
```

`make build-scan` builds it to `bin/anonde-scan` with `CGO_ENABLED=0`.

Or with `go install`, from a release that includes `anonde-scan`:

```bash
go install github.com/anonde-io/anonde/cmd/anonde-scan@latest
```

The Go version required is the one in `go.mod`. The build needs no CGO;
set `CGO_ENABLED=0` for a static binary.

## Quick start

```bash
anonde-scan .                                   # scan the current directory
anonde-scan docs/ README.md                     # several paths
git diff | anonde-scan -                        # standard input
anonde-scan --format json . > pii.json          # machine-readable report
anonde-scan --entities EMAIL_ADDRESS,IBAN_CODE .  # only some entity types
anonde-scan --language en,de .                  # German and English recognizers
anonde-scan --list-entities --language de       # what can be detected
```

Text output, one line per finding (`path:line:column`, which editors and
terminals turn into links). This is a real run over a directory holding
`README.md`, `docs/a.md` (an email address on line 4) and a PNG:

```text
$ anonde-scan .
docs/a.md:4:10: EMAIL_ADDRESS score=1.00 recognizer=EmailRecognizer
anonde-scan: 1 finding in 1 file; scanned 2 files, skipped 1 (1 binary)
anonde-scan: failed: 1 finding, --fail-on is 1 (exit 1)
anonde-scan: matched values are not printed; pass --show-values to print them
```

Findings go to standard output. Warnings, errors and the summary go to
standard error, so `--format json` and `--format sarif` output on standard
output is always a single valid document.

## Flags

Flags may come before or after the paths. Everything after `--` is a path.
When the paths come from another program (`xargs`, `git ls-files`), end the
flags with `--`, so that a file named like a flag (`--help`, `--fail-on=0`)
is read as a path and not as a flag.

| Flag | Default | Meaning |
|---|---|---|
| `--format FORMAT` | `text` | `text`, `json`, `github` or `sarif` (see [Output formats](#output-formats)). |
| `--entities LIST` | all | Only report these entity types. Comma-separated, repeatable, case-insensitive. An entity type that no recognizer for `--language` can emit is an error (exit 2), so a typo cannot turn the gate into a silent no-op. |
| `--language LIST` | `en` | Recognizer language(s), comma-separated. Region suffixes are dropped (`en-US` and `en_US` mean `en`). With several, the engine runs once per language and the results are merged, with overlaps resolved once. A language with no language-specific recognizer is a warning: only the language-independent recognizers run for it. Many national ID types are registered under `en` only, so for German text use `--language en,de`, not `de` alone (compare the two `--list-entities` outputs). |
| `--threshold SCORE` | `0.3` | Minimum score, from 0 to 1. The default is the anonde server's default score threshold (a test keeps the two equal). |
| `--config PATH` | none | A recognizer config file in the server's `ANONDE_RECOGNIZERS_CONFIG` format ([CONFIG.md](CONFIG.md)): adds its custom recognizers and turns off the built-ins it lists under `disable`. Their entity types work with `--entities` and `--list-entities`. The file is validated as the server validates it: a missing or invalid file is an error (exit 2), and every problem in an invalid file is printed with its file and, where known, its line and column (`file:line:col:`). A custom recognizer whose score is below `--threshold` and that has no context words is a warning, `anonde-scan: warning: <path>:<line>:<col>: ...`. |
| `--allow VALUE` | none | Never report a match equal to `VALUE` (case-insensitive, surrounding spaces ignored). Repeatable, one value per flag, so values may contain commas. |
| `--exclude GLOB` | none | Skip files and directories whose base name or slash-separated path matches `GLOB` ([`path/filepath.Match`](https://pkg.go.dev/path/filepath#Match) syntax; no `**`). Repeatable. A matching directory is not entered, and a file named on the command line is skipped when one of its parent directories below the working directory matches. |
| `--max-file-bytes N` | `10485760` | Do not read text files larger than `N` bytes. Such a file makes the scan incomplete (exit 3): raise `N` or `--exclude` the file. The default is the server's default request cap (`MAX_CONTENT_BYTES`, 10 MiB). |
| `--fail-on N` | `1` | Exit 1 when there are at least `N` findings. `0` never fails on findings (report only). |
| `--show-values` | off | Print matched values in clear text, in every format. |
| `--list-entities` | | Print the entity types for `--language`, one per line, and exit 0. |
| `--version` | | Print the version and exit 0. |
| `-h`, `--help` | | Print usage and exit 0. |

## Exit codes

| Code | Meaning |
|---|---|
| `0` | The scan completed, and there were no findings, or fewer than `--fail-on`, or `--fail-on 0`. |
| `1` | The scan completed with at least `--fail-on` findings. |
| `2` | Invalid flags or arguments (unknown flag, bad value, unknown entity type, no paths), or a `--config` file that is missing or invalid. Nothing was scanned. |
| `3` | The scan is incomplete: at least one path could not be read or analyzed (a recognizer failed on it, for example), a text file was over `--max-file-bytes`, or the report could not be written. `3` wins over `1`. Findings from the files that were scanned are still reported. |

A text file that was not scanned may hold PII, so it never lets the gate
pass. Binary files and the symlinks, devices and pipes met while walking
are skipped without changing the exit code.

## What gets scanned

- **Paths.** A file named on the command line is scanned. A directory is
  walked recursively in lexical order. `-` reads standard input, reported as
  `stdin`. A path given twice is scanned once.
- **Version-control metadata.** Directories named `.git`, `.hg` and `.svn`
  are not entered while walking. A file inside them named on the command
  line is still scanned.
- **Excludes.** `--exclude` applies to everything found while walking, and
  to files named on the command line together with their parent directories
  below the working directory, so `--exclude testdata` also drops
  `testdata/sub/a.txt` passed by `xargs`. The working directory and the
  directories above it never match, so where the repository is checked out
  cannot exclude a file named by its absolute path. It never applies to a
  directory named on the command line, so `--exclude '.*' .` skips dot-files
  and still scans `.`.
- **Symbolic links** found while walking are not followed (they can point
  outside the tree, or loop) and are reported as skipped `not_regular`, as
  are devices, sockets and pipes. A link named on the command line, to a
  file or to a directory, is followed.
- **Binary files.** A file whose first 8000 bytes contain a NUL byte is
  binary and skipped. This is git's own rule (`buffer_is_binary` in git's
  `xdiff-interface.c`), with one exception for UTF-16, below.
- **Size cap.** A file larger than `--max-file-bytes` is not read. If its
  head is binary it is a quiet binary skip. Otherwise it is a `too_large`
  skip that makes the scan incomplete (exit 3), reported as an error on
  standard error, an `::error` annotation in `github` format and an error
  notification in SARIF. Standard input and pipes are read up to the cap.
- **Encoding.** Files are read as UTF-8. A file that starts with a UTF-16
  byte order mark (as written by Windows PowerShell 5.1 `Out-File` or an
  Excel "Unicode Text" export) is decoded from UTF-16 and scanned; its
  `start_byte` and `end_byte` still point into the UTF-16 file. UTF-16
  without a byte order mark, and UTF-32, are skipped as binary: convert them
  to UTF-8 first. A leading byte order mark is not passed to the analyzer
  and does not count as a column; `start_byte` and `end_byte` still count
  its bytes, so they stay offsets into the file.
  Each invalid UTF-8 byte (in a Latin-1 or Windows-1252 file, say) is
  analyzed as `?`, so context words stay aligned with the text, and counts
  as one column; `--show-values` prints the file's own bytes.
- **Whole-file analysis.** Each file is analyzed as one text, so context
  words on a neighbouring line still boost a score. (`presidio-cli`
  analyzes each line on its own.)

## Output formats

### Positions

Lines and columns are 1-based. Columns count Unicode code points, so `ü` or
an emoji is one column. A line ends at `\n` (`\r\n` works the same). End
positions point one past the last character of the match, as in SARIF.
JSON also carries exact byte offsets into the file.

### `text`

```text
PATH:LINE:COLUMN: ENTITY_TYPE score=SCORE recognizer=NAME
```

With `--show-values`, ` value="..."` is appended, Go-quoted, so a value
with a newline or an escape sequence stays on one line.

File names and values come from the scanned repository, and CI logs are
parsed for [workflow commands](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-commands).
So a path is printed Go-quoted when it has control characters, starts with
`::` (after leading spaces), or contains `##[` (the runner's legacy command
marker, matched anywhere in a line); in quoted text `##[` is written
`#\x23[`. The same applies to error text on standard error. JSON and SARIF
output write `##[` as `#\u0023[`, which decodes to the same string.

### `json`

One document on standard output (the same run as in Quick start; the
version string depends on how the binary was built):

```json
{
  "tool": { "name": "anonde-scan", "version": "(devel)" },
  "findings": [
    {
      "path": "docs/a.md",
      "line": 4,
      "column": 10,
      "end_line": 4,
      "end_column": 30,
      "start_byte": 46,
      "end_byte": 66,
      "entity_type": "EMAIL_ADDRESS",
      "score": 1,
      "recognizer": "EmailRecognizer"
    }
  ],
  "skipped": [
    { "path": "assets/logo.png", "reason": "binary", "size_bytes": 16 }
  ],
  "errors": [],
  "summary": {
    "files_scanned": 2,
    "files_with_findings": 1,
    "files_skipped": 1,
    "findings": 1,
    "by_entity": { "EMAIL_ADDRESS": 1 },
    "errors": 0,
    "unscanned": 0,
    "complete": true,
    "fail_on": 1,
    "exit_code": 1
  }
}
```

- `findings`, `skipped` and `errors` are always arrays, never `null`.
- `value` (the matched text) is present only with `--show-values`.
- `reason` is `binary`, `too_large` or `not_regular`. `size_bytes` is
  absent when the size is unknown (standard input, pipes, symlinks).
- `end_column` and `end_byte` are exclusive.
- `errors` counts paths that could not be read or analyzed. `unscanned`
  also counts text files over `--max-file-bytes`; `complete` is
  `unscanned == 0`. Check `complete` to know whether every file was
  scanned.

### `github`

[GitHub Actions workflow commands](https://docs.github.com/en/actions/reference/workflows-and-actions/workflow-commands),
which GitHub shows as annotations on the pull request:

```text
::error file=docs/a.md,line=4,endLine=4,col=10,endColumn=30,title=PII%3A EMAIL_ADDRESS::EMAIL_ADDRESS detected by EmailRecognizer (score 1.00)
```

- The level follows the outcome: `error` when the findings fail the run
  (`--fail-on`), `warning` otherwise. (`presidio-cli` uses `error` only for
  a score of 1.0.)
- Each file that was not scanned (over the size cap, or unreadable) gets an
  `::error`.
- Values are escaped like `@actions/core` does (`%`, CR and LF in messages;
  also `:` and `,` in properties), so every command stays on one line and a
  file name or value cannot inject another workflow command.
- Paths are as given. Relative paths from the repository root work best;
  the runner also maps absolute paths under `$GITHUB_WORKSPACE`.
- With many findings, GitHub may not show every annotation on the pull
  request; every finding is always in the step log.

### `sarif`

[SARIF 2.1.0](https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/sarif-v2.1.0-errata01-os-complete.html),
for [GitHub code scanning](https://docs.github.com/en/code-security/code-scanning/integrating-with-code-scanning/sarif-support-for-code-scanning)
or any SARIF viewer.

- One rule per entity type found (`ruleId` is the entity type, for example
  `EMAIL_ADDRESS`), with the short description, full description and help
  text that GitHub requires.
- Each result has one location with a full region. `columnKind` is
  `unicodeCodePoints`.
- Relative paths stay relative, with forward slashes and percent-encoding
  (GitHub resolves them from the repository root). Absolute paths become
  `file://` URIs.
- Result level follows the outcome, as in `github` format.
- `invocations[0]` carries `exitCode`, `executionSuccessful` (false when the
  scan is incomplete) and an error notification per file that was not
  scanned (over the size cap, or unreadable). GitHub code scanning does not
  read these notifications, which is why the recipe below relies on the
  exit code.
- No `partialFingerprints`: GitHub's `upload-sarif` action computes them.
  With `--show-values` the value is in the message and in `region.snippet`.
- GitHub accepts at most 25,000 results per run and shows the top 5,000
  (its SARIF support page). Scanning every entity type over a large
  repository can exceed that; use an `--entities` list.

## CI recipes

### GitHub Actions: annotations

```yaml
name: pii-scan
on: [pull_request]
jobs:
  scan:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with:
          go-version: stable
      # Pin a release tag instead of @latest so a new release cannot
      # change what the gate detects without a commit.
      - run: go install github.com/anonde-io/anonde/cmd/anonde-scan@latest
      - run: >-
          anonde-scan --format github
          --entities EMAIL_ADDRESS,PHONE_NUMBER,CREDIT_CARD,IBAN_CODE
          --exclude go.sum --exclude go.mod
          -- .
```

### GitHub Actions: code scanning (SARIF)

```yaml
name: pii-code-scanning
on: [push, pull_request]
jobs:
  scan:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      security-events: write
      actions: read # needed for private repositories
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with:
          go-version: stable
      - run: go install github.com/anonde-io/anonde/cmd/anonde-scan@latest # pin a tag
      # --fail-on 0: report to code scanning without failing this step.
      - run: >-
          anonde-scan --format sarif --fail-on 0
          --entities EMAIL_ADDRESS,PHONE_NUMBER,CREDIT_CARD,IBAN_CODE
          --exclude go.sum --exclude go.mod
          -- . > anonde.sarif
      - uses: github/codeql-action/upload-sarif@v4
        with:
          sarif_file: anonde.sarif
          category: anonde-scan
```

Exit code `3` still fails the step when a file could not be scanned
(unreadable, or over `--max-file-bytes`), and the upload step then does not
run, so an incomplete scan is never uploaded as a clean one.

### Only tracked files, or only staged files

`anonde-scan` does not read `.gitignore`. To scan exactly what git tracks:

```bash
git ls-files -z |
  xargs -0 -r anonde-scan --entities EMAIL_ADDRESS,IBAN_CODE --exclude go.sum --exclude go.mod --
```

As a pre-commit hook, on the staged files only (this scans the working-tree
copy of each staged file):

```bash
git diff --cached --name-only -z --diff-filter=ACMR |
  xargs -0 -r anonde-scan --entities EMAIL_ADDRESS,IBAN_CODE --exclude go.sum --exclude go.mod --
```

The trailing `--` makes every file name a path, even one named like a flag.
`xargs` may split a long list over several runs and then exits `123` if
any run exited non-zero; treat any non-zero exit as a failure.

## Accuracy and noise

`anonde-scan` runs the same pattern recognizers as the anonde server with
`ANALYZER_BACKEND=patterns`, at the same default threshold.

- Some recognizers lower the score when a checksum fails instead of
  dropping the match, which is the leak-safe choice. For example a 16-digit
  number that fails the Luhn check is still a `CREDIT_CARD` at score 0.3,
  which the default `--threshold 0.3` keeps; a context word nearby (such as
  "card") raises that score further. Raise `--threshold` to drop such
  matches.
- Lockfiles and generated files are a common source of noise. In `go.sum`
  and `go.mod`, the 14-digit timestamps inside Go pseudo-versions match the
  `CREDIT_CARD` shape, and some pass the Luhn check, so even a higher
  `--threshold` does not silence them all. The CI recipes above exclude
  both files.
- `UUID` and `GEO_COORDINATES` findings score exactly `0.3`, which the
  default `--threshold 0.3` keeps, so request IDs, object IDs and
  coordinates in source trees, logs and fixtures are reported. Leave them
  out with an `--entities` list, or raise `--threshold` above `0.3`.
- Names, organizations and places come only from heuristic pattern
  recognizers, because there is no NER model. Their recall is limited, and
  together with the format-only ID types they produce most of the false
  positives, especially on source code and prose.

For a CI gate, start from an explicit `--entities` list of the types that
matter for your repository, then use `--allow` for known test values and
`--exclude` for fixture directories.

## Differences from presidio-cli

| | presidio-cli | anonde-scan |
|---|---|---|
| Engine | Presidio analyzer with spaCy NER | anonde patterns engine, no NER |
| Configuration | `.presidiocli` YAML file, `-c`, `-d` | flags, plus `--config` for custom recognizers ([CONFIG.md](CONFIG.md)) |
| Formats | `standard`, `colored`, `parsable`, `github`, `auto` | `text`, `json`, `github`, `sarif` |
| Analysis unit | one line at a time | the whole file |
| Values in output | never printed | omitted unless `--show-values` |
| Annotation level | `error` only when score is 1.0 | `error` when the findings fail the run |
| Exit codes | `0` none, `1` findings or bad config, `2` bad arguments | `0`, `1` findings, `2` bad arguments or bad `--config`, `3` incomplete scan |
| Binary detection | skips files that are not valid UTF-8, or that have control bytes in the first 1024 bytes | skips files with a NUL byte in the first 8000 bytes (git's rule); other files, including non-UTF-8 text and UTF-16 with a byte order mark, are scanned |
| Size cap | none | `--max-file-bytes`; an unread text file fails the scan (exit 3) |
