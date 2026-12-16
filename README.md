# Ouro

Release version: **0.2.0**. `VERSION` is embedded in the executable at build time.

Ouro is a deterministic quality-gate runner for an existing Git repository. It
runs configured checks, stores immutable per-run evidence, and returns a
versioned result for the active agent or CI process. Ouro does not launch
models, providers, agent sessions, or nested harnesses.

## Requirements

- Git, and an existing Git repository to check.
- Go, to install from source or run `ouro update`. The version in `go.mod` is the minimum.
- `curl` and `sha256sum` (or `shasum`) to install a release binary.
- `make`, only for `make install`.
- Optional analyzers: `golangci-lint`, `govulncheck`, `ruff`, `gremlins`, `pip-audit`, CodeQL, and SonarQube.
  Ouro installs its pinned analyzers only with the explicit `--install-missing` flag.
  It never installs CodeQL or SonarQube.

## Install

Install the latest release binary:

```sh
curl -fsSL https://raw.githubusercontent.com/VBenevides/Ouro/main/install.sh | sh
```

The script finds the latest GitHub release, downloads the Linux x86-64 binary and
its `.sha256` file, verifies the checksum, and moves the binary to
`~/.local/bin/ouro`. It warns when another `ouro` comes first on `PATH`.
Release binaries support Linux x86-64 only, and the release install does not need Go.

| Variable | Default | Purpose |
| --- | --- | --- |
| `OURO_VERSION` | latest release | Release version to install, for example `0.2.0`. |
| `OURO_INSTALL_DIR` | `~/.local/bin` | Directory for the `ouro` executable. |
| `OURO_REPO` | `https://github.com/VBenevides/Ouro` | HTTPS repository that hosts the release. |

To install from a checkout, run `make install`. It builds `dist/ouro` and copies it
to `$(PREFIX)/bin`. The default `PREFIX` is `~/.local`. Use
`make install PREFIX=/usr/local` to change it. `make uninstall` removes the file.
Source installs need Go and work on the current platform.

To build Linux and Windows amd64 executables, run `./build.sh`. The outputs go to
`dist/` by default.

Verify the installation:

```sh
ouro version
ouro quality --plan
```

## Update

```sh
ouro update --check   # report only
ouro update           # build main and replace the running executable
```

`ouro update` reads `VERSION` on the `main` branch. If that version is newer than the
running version, Ouro clones `main`, builds it with Go, and replaces the executable.
If the build fails, the old executable stays in place. The directory of the
executable must be writable. Ouro does not verify a checksum, so it trusts the
content of `main`. A release is published when someone raises `VERSION` on `main`.

## Install the agent skill

`ouro skill` prints the embedded `ouro-quality` SKILL.md. Save it in the skills
directory of your agent host:

```sh
mkdir -p ~/.claude/skills/ouro-quality
ouro skill > ~/.claude/skills/ouro-quality/SKILL.md
```

Other hosts use a different directory, such as `~/.omp/agent/skills/` or
`~/.codex/skills/`. See [Skills](#skills).

## Initialize and inspect

```sh
go run ./cmd/ouro init
go run ./cmd/ouro doctor
```

`ouro init` detects language components and external tools. It selects the `fast`
quality profile by default, even when CodeQL or SonarQube is available. Use
`ouro init --level fast|complete` to choose explicitly. It enables
CodeQL when `codeql` is installed and SonarQube when `SONAR_HOST_URL` and
`SONAR_TOKEN` are available. Use `ouro init --force` to refresh an existing
configuration after these inputs change. Quality configuration is stored in
`.ouro/config.yaml`.

### Languages

Ouro supports the following languages. It adds gates only for languages it finds
in the project. Ouro also skips a gate when the project does not configure the
tool that the gate needs.

| Language | Detected from | Notes |
| --- | --- | --- |
| Go | `go.mod`, `go.work`, `.go` files | None. |
| Rust | `Cargo.toml`, `Cargo.lock`, `.rs` files | Unit tests inside `.rs` files count as test evidence for `rust-test`. |
| Python | `pyproject.toml`, `requirements.txt`, `setup.py`, `setup.cfg`, `.py` files | `python-typecheck` uses Pyright when configured, otherwise Mypy. |
| JavaScript | `package.json`, `.js`, `.jsx`, `.mjs`, `.cjs` files | Prettier and ESLint run by default. Biome replaces both when configured. |
| TypeScript | `tsconfig.json`, `.ts`, `.tsx` files | `typescript-typecheck` runs only when `tsconfig.json` exists. |
| C | `.c` and `.h` files | `CMakeLists.txt` or `meson.build` groups the sources. `clang-tidy` needs `compile_commands.json`. `clang-format` needs `.clang-format`. |
| C++ | `.cc`, `.cpp`, `.cxx`, `.hpp`, `.h` files | A `.h` file counts as C++ when the component has C++ sources. `CMakeLists.txt` or `meson.build` groups the sources. Tests use a CMake workflow preset. |
| C# | `.cs`, `.csproj`, `.sln` | Ouro targets the single solution or project in the folder. Two solutions in one folder skip the gates. |
| Java | `.java`, `pom.xml`, `build.gradle` | Ouro uses `mvnw` or `gradlew` when present and also reads `build.gradle.kts`. Spotless, Checkstyle, PMD, SpotBugs, PIT, and Dependency-Check run only when the build file names them. |

Ouro creates a component from a supported project manifest or from at least two
source files of the same language. One source file without a manifest is a stray
file and does not create a component. A `CMakeLists.txt` or `meson.build` file
groups source files but does not create a component by itself. For C and C++,
`compile_commands.json` is not detection evidence: the `c-tidy` and `cpp-tidy`
gates use it only after the component exists. When no component is detected,
`--plan` reports `no-language-components` and, for each source set below this
threshold, `component-needs-more-evidence` with the language, root, and file
count. Kotlin and Ruby sources are reported as unsupported profiles.

### Missing tools

Before `ouro quality` runs any gate, it checks that each tool for a detected language
exists. If a tool is missing, Ouro exits with exit code 10 and runs nothing. The
message lists each missing tool and names two options:

- `--skip-missing` runs the gates that can run. A skipped required gate gives `BLOCKED`.
- `--install-missing` installs the missing tools that Ouro can install, then runs.

Use only one of the two flags. Together they give exit code 2. `--plan` and `--item`
never install. Exit code 1 means a gate failed. Exit code 2 means a usage error.

Ouro looks for a tool in this order:

1. The explicit path in the gate command or its override.
2. `PATH`.
3. `~/.ouro/tools`, then `<project>/.ouro/tools`.

`--install-missing` installs into `~/.ouro/tools`, so every project shares one copy.
If Ouro cannot write there, for example in a sandbox, it installs into
`<project>/.ouro/tools`. Set `OURO_HOME` to use another shared directory. A tool on
`PATH` always wins over an installed copy.

Ouro installs pinned versions. `golangci-lint`, `ruff`, and `gremlins` come as
release archives. Ouro downloads each archive over HTTPS and checks its SHA-256
against [`internal/provision/tools.lock.json`](internal/provision/tools.lock.json).
A mismatch stops the install and leaves no file. `govulncheck` builds from source
with `go`, and `pip-audit` installs with `python3`.
Ouro does not install language toolchains, build tools such as `mvn` or
`gradle`, other analyzers such as `cppcheck` or `clang-tidy`, project
dependencies, CodeQL, or Sonar. You configure them yourself.

### Gates by level

`complete` runs every `fast` gate and then the gates below. Each gate belongs to one level.
A full mutation run happens only in `complete`. Mutation gates are advisory.
A language with no standard race tool has no race gate.

| Language | `fast` | `complete` only |
| --- | --- | --- |
| Go | `go-format`, `go-vet`, `go-lint`, `go-test`, `go-race` | `go-vulncheck`, `go-mutation` (Gremlins, needs `.gremlins.yaml`) |
| Rust | `rust-format`, `rust-check`, `rust-clippy`, `rust-test` | `rust-dependency-audit`, `rust-mutation` |
| Python | `python-format`, `python-ruff`, `python-typecheck`, `python-test` | `python-dependency-audit`, `python-mutation` |
| JavaScript, TypeScript | `javascript-format`, `javascript-lint`, `javascript-test`, `typescript-format`, `typescript-lint`, `typescript-test`, `typescript-typecheck` | `javascript-dependency-audit`, `javascript-mutation`, `typescript-dependency-audit`, `typescript-mutation` |
| C, C++ | `c-format`, `c-lint`, `c-tidy`, `c-test`, `cpp-format`, `cpp-lint`, `cpp-tidy`, `cpp-test` | None |
| C# | `csharp-format`, `csharp-build`, `csharp-test` | `csharp-dependency-audit`, `csharp-mutation` |
| Java | `java-format`, `java-build`, `java-checkstyle`, `java-pmd`, `java-spotbugs`, `java-test` | `java-dependency-audit`, `java-mutation` |

CodeQL and Sonar run in `complete`. You configure both yourself. Ouro never installs them.

Ouro maps each quality profile to one CodeQL language name. C and C++ use `cpp`,
C# uses `csharp`, Java uses `java`, TypeScript uses `javascript`, and Go and
Python use their own names. The `c-cpp` and `java-kotlin` aliases are accepted.

### Project-defined gates

When the repository has no standard build or Ouro does not model the tool, add a
generic gate under the stage list in `.ouro/config.yaml`:

```yaml
quality:
  fast:
    commands:
      - name: c-syntax
        command: ["gcc", "-fsyntax-only", "hello.c"]
        required: true
        timeout: 2m
```

The key is `commands`. Each item takes `name`, `command` (or `run`), and optional
`required`, `timeout`, `mode`, and `category`. Generic gates appear in `--plan`
and run even when no language component is detected, so a project without a
standard build can still have a deterministic check. Configure them only to run
the checks the project really needs. Do not use them to bypass, weaken, or hide
existing gates.

`ouro quality --plan` reports discovered components, selected checks,
requirements, executable readiness, omissions, and unsupported languages. It
does not run project gates or contact external services. A zero exit means local
preflight is complete; it is not a quality pass.

Run `ouro quality --item` to list all applicable configured items for this project,
across all stages, without running gates. Add `--json` for an `items` array.
The list includes items whose tools are missing; listing does not prove readiness.
Use an exact name from that list, including case; aliases are not supported:
`ouro quality --item sonar` or `ouro quality --item go-lint`.
Repeat `--item` or separate exact names with commas to select multiple checks,
for example `ouro quality --item codeql,go-lint`. Items must be enabled by the
repository configuration and included in the selected execution stage; use
`--stage complete` for CodeQL or SonarQube when needed.
Combine a named selection with `--plan` to inspect only selected items.
A targeted pass applies only to those checks, not to the full quality profile.

Before every quality execution (`fast` or `complete`), Ouro reports
prerequisite readiness for all selected language-specific and configured checks.
For missing executables, it instructs you to install the tool and run quality
again. Complete runs also make bounded, read-only Sonar endpoint and
authentication requests when Sonar is selected. Unavailable checks are skipped
with diagnostic reasons while available checks continue;
required unavailable checks still block a pass. JSON execution writes readiness
messages to stderr and preserves structured results on stdout. These readiness
checks do not provision services or prove project permissions or a quality pass.

Quality execution handles Ctrl+C and SIGTERM by cancelling active commands and
persisting an incomplete/cancelled result. On Unix, cancellation terminates the
command process group. Before gates start, each run records immutable
`started.json` evidence; this is never a result or a completion claim. A run
without a valid completed result must be treated as incomplete, not passed.
SIGKILL, host failure, or power loss cannot be handled by the parent: descendants
may remain alive and need operator cleanup. On non-Unix platforms, cancellation
currently stops the direct child only; descendant cleanup is not guaranteed.

Configure `quality.keep_artifacts_window` in `.ouro/config.yaml` to control run
artifact retention. It defaults to `5`: when a new run starts, Ouro keeps that
run and the four preceding runs intact. Older completed runs retain only regular
`.json` files in their run root; analyzer databases, coverage files, Markdown
reports, and other artifacts are deleted. `completion.json` preserves completion
and baseline history after the original marker is removed. Set the window to `0`
to disable cleanup. Negative values are invalid. Unfinished runs and newer
concurrent runs are not pruned. Cleanup failures stop execution with an error;
already-removed artifacts cannot be recovered by increasing the window.

CodeQL defaults to a 15-minute overall operation budget, including version
checks, database creation, and analysis of every selected language. Each
individual command also has a 30-minute cap; the earliest parent, operation,
or command deadline wins. Configure `quality.codeql.timeout` explicitly when
a justified workload needs another overall budget. Timeout diagnostics report
the phase and budgets; incomplete analysis never counts as passed.

By default, Ouro creates fresh CodeQL databases. To opt into incremental
overlay analysis, add `incremental: true` under `quality.codeql` in
.ouro/config.yaml:

```yaml
quality:
  codeql:
    incremental: true
```

The first eligible scan creates a reusable base under
.ouro/quality/codeql/overlay-cache. Later scans copy that immutable base and
extract added, modified, and deleted source files. Every run still produces
its own SARIF report, including findings in unchanged code; this is not
diff-only alert filtering. Only completed analyses publish bases (including
analyses with blocking findings). Failed scans never replace a valid base.
Overlay results are not promoted to bases.

This initial implementation supports Go and JavaScript/TypeScript with
CodeQL >= 2.24.2 and Git >= 2.38. Run at the Git repository root with the index
matching the working tree. Ouro never stages files. Unstaged changes,
untracked/ignored files outside .ouro and .agent-work, submodules, tracked
symlinks, unsupported languages, and a busy cache fall back to full analysis.
A clean analysis checkout is recommended, especially for projects with
ignored dependency/build directories. Changes to dependencies or other
non-source tracked files rebuild the base. CLI, Go/Node toolchain versions,
resolved query-packs, languages, source-root, and execution-environment
changes also invalidate compatibility.

Cache decisions and failures are recorded in analyzer stderr. An incremental
analysis failure retries ordinary full analysis at most once within the same
overall timeout; cancellation does not retry. Cache copies reject symlinks
and are limited to 100,000 files/32 GiB. Interrupted cache writers may leave
an overlay-cache/lock directory: confirm that no writer is running before
removing that lock. A busy/interrupted lock never blocks a full scan.

CodeQL's query-compilation caches are separate and can also speed up later
runs. Do not clear shared caches merely to reproduce a slow run. See the
[incremental analysis guide](https://docs.github.com/en/code-security/how-tos/find-and-fix-code-vulnerabilities/scan-from-the-command-line/incremental-analysis)
and [CodeQL command reference](https://docs.github.com/en/code-security/reference/code-scanning/codeql/codeql-cli-manual/database-analyze).

## Run quality

`fast` and `complete` are the two quality levels. The `complete` level includes
the `fast` gates. Ouro rejects the removed `deep` and `strict` names with an
error. Rename `deep` to `complete` and delete `strict` in `.ouro/config.yaml`.
Without `--stage`, Ouro uses `quality.profile` or `fast`:

```sh
go run ./cmd/ouro quality --root "$PWD" --json
go run ./cmd/ouro quality --stage fast --json
go run ./cmd/ouro quality --stage complete --run-id release-check --json
```

Every execution creates an immutable folder under `.ouro/runs/<run-id>-.../`.
The JSON command result contains `status`, `run_path`, `result_path`,
per-run report paths, the aggregate `result`, and an actionable `summary`.
Detailed gate output and analyzer reports stay in that run folder. Do not infer
the current result from a mutable shared report.

Artifact writers use these locations:

- Quality history (`internal/quality/history.go`) stores results and summaries under `.ouro/runs/<run-id>/`.
- Workflow gate execution (`internal/workflow/quality.go`) uses run-scoped log paths.
- Scanner integrations keep shared state under `.ouro/quality/`.
- Agent shell commands control their own redirections. CLI storage rules cannot constrain those commands.

### Execution resources and caches

Configure resource limits in `.ouro/config.yaml`:

```yaml
quality:
  max_parallel_gates: 2
  scratch_dir: /path/to/existing/scratch
```

`quality.max_parallel_gates` must be a positive integer when set.
It limits parallel stages and does not make sequential stages parallel.
Without this setting, stages with Rust gates run one gate at a time.
Other parallel stages keep their existing concurrency.

`quality.scratch_dir` selects the parent directory for isolated input mirrors.
The directory must exist and be writable. Relative paths resolve from the project root.
If omitted, Ouro uses the operating system temporary directory.
A creation failure stops preparation instead of falling back to another directory.
At quality start, Ouro recovers abandoned mirrors only when their recorded owner process is proven ended.
Recovery checks the selected scratch directory and reports bytes freed.
Platforms without an owner-liveness check preserve owned mirrors.

Cargo gates reuse `.ouro/quality/target` in the source project rather than a temporary mirror target.
An explicit gate `CARGO_TARGET_DIR` must be absolute.
Caller Cargo environment variables are not forwarded into gates. Explicit gate environment settings remain effective.
Mirror copies preserve file modification times for build-cache reuse.

Managed `cargo audit` gates share `.ouro/quality/advisory-db`.
Ouro fetches the database once before the audits, then runs them with `--no-fetch`.
An explicit `--db` remains under user control.
An explicit `--no-fetch` requires an existing shared database.

Cold and warm builds use the same configured gate timeout.
Use `quality.timeouts` or the gate's `timeout` to adjust the limit.
Timeout diagnostics identify the gate, command, and configured limit.

### Coverage availability

Sonar reports record `coverage_input` as `configured` or `not_configured`.
Without a configured report, coverage displays as `Not measured`, even if Sonar returns zero.
A configured report with a zero measure still displays measured zero.
If Sonar returns no coverage measure for a configured report, Ouro warns that the import is unverified.
These availability statements do not change the server's quality-gate decision.

### Group old runs

Run `ouro runs group [--root PATH] [--size 10] [--keep 2] [--dry-run]` to move
older runs into folders such as `.ouro/runs/runs-001_010/`.

- A group moves when every run number in its window exists, regardless of completion state.
- Ouro moves each directory intact. Incomplete runs remain incomplete after the move.
- The newest `--keep` runs stay at the root of `.ouro/runs`. A group with one of them stays whole.
- Duplicate run numbers and occupied destinations stop the command before any move.
- `--dry-run` lists the moves and changes nothing. A repeated call moves nothing more.
- Stored paths in `result.json` do not change. Ouro finds a grouped run by its run ID.
- Run history, baseline selection, `keep_artifacts_window`, and new run numbers include grouped runs.
- An interrupted command leaves every run readable. Run it again to finish.
- Group folder names use at least three digits and grow with the run number, for example `runs-0991_1000`.

Preview grouping before applying it:

```sh
ouro runs group --root "$PWD" --dry-run
ouro runs group --root "$PWD"
```

Do not group runs while quality executions are active.
Do not run multiple grouping commands concurrently.
After grouping, inspect moved artifacts inside their group folders instead of assuming old paths still exist.

Loose files from earlier sessions do not identify their writer. Check command
history before assigning ownership or moving files.

`PASS` and `PASS_WITH_WARNINGS` exit 0. `FAIL`, `BLOCKED`, `NOT_CONFIGURED`,
`STALE`, `ERROR`, and `CANCELLED` exit 1. Advisory failures remain visible as
warnings and are not clean passes.
A required planned gate that does not run produces `BLOCKED`.
An omitted advisory gate produces `PASS_WITH_WARNINGS`. Reports include omission reasons.

### Configured paths

Ouro expands a path only in these fields:

- The first word of a gate command, and the `quality.codeql.executable` and `quality.sonar.executable` values.
- The value of `--file` in a `cargo audit` gate command.

Three forms work, and only at the start of the value: `~`, `$HOME`, and `${ROOT}`.
`${ROOT}` is the project mirror during a gate run, so a lock file stays inside the mirror.
A relative `--file` value also resolves inside the mirror.
Ouro does not use a shell. A path with spaces stays one argument.
An unset home directory or any other `$` or `~` form stops the gate with an error that names the value.

## External tools and services

Provisioning and service lifecycle actions are explicit and operator-supplied:

```sh
go run ./cmd/ouro setup --tool NAME --executable COMMAND
go run ./cmd/ouro services --action start --executable COMMAND
go run ./cmd/ouro services --action stop --executable COMMAND
```

Ouro never installs dependencies during a quality run. Keep credentials in the
environment named by the configured token field.

If `govulncheck` reports a Go toolchain mismatch, rebuild it with the active
toolchain using `go install golang.org/x/vuln/cmd/govulncheck@latest`.

If a SonarQube background task fails during indexing, inspect its Compute Engine
and Elasticsearch logs. A flood-stage disk watermark makes indices read-only;
free space below the high watermark and verify the blocks clear before rerunning.
A completed analysis can still fail its quality gate on coverage or findings.

## Using Ouro from an agent

Ouro ships no host extensions or plugins. An agent uses it through the
`ouro-quality` skill (see [Skills](#skills)) and the compiled executable. If
`ouro` is not on `PATH`, set `OURO_BIN`:

```sh
export OURO_BIN=/opt/ouro/bin/ouro
```

The skill runs the structured `ouro quality --json` command. The active agent
remains the agent and owns source edits, tools, permissions, and commits.

Verify the executable before use:

```sh
if [ -n "${OURO_BIN:-}" ]; then test -x "$OURO_BIN"; else command -v ouro; fi
"${OURO_BIN:-ouro}" version
```

## Skills

`skills/ouro-quality/SKILL.md` is the single skill for every agent host. The
binary embeds it, so `ouro skill` always matches the installed version. The skill
sets `disable-model-invocation: true`, so the user must invoke it explicitly.
Hosts that do not support that field ignore it. After you edit the file, rebuild
`ouro` to update the embedded copy.

## Development checks

```sh
go test ./...
go vet ./...
```

### Refresh the pinned tools

The maintainer runs `local/update-dependencies.sh` to read the latest releases and rewrite
`tools.lock.json`. The script needs `curl` and `jq`. It writes the file only when it finds
every hash. Review the diff and commit the lock file.

### Create a release

1. Set `VERSION` and add its entry to `CHANGELOG.md`.
2. Commit and push the release commit.
3. Run `./scripts/release.sh --publish`.

The script builds the Linux x86-64 binary with `CGO_ENABLED=0`, rejects a
dynamically linked file, and writes `dist/releases/ouro-v<version>-linux-amd64`
and its `.sha256` checksum. It creates the `v<version>` tag and attaches the
binary and checksum to the GitHub release. The release notes contain install
steps and the `CHANGELOG.md` entry for the version. The script pushes only the
tag, not the branch, and requires a clean working tree.

Run `./scripts/release.sh` without `--publish` to build and inspect the files
first. Publishing needs `gh` and `gh auth login`. The script needs `readelf` and
`sha256sum`.
