---
name: ouro-quality
description: Run and remediate the Ouro quality gate, initialize a project, install missing analyzers, and group older run directories with ouro runs group.
disable-model-invocation: true
---

# Ouro quality

The active agent owns source edits, tools, permissions, and commits. Ouro only
runs the deterministic quality gate and returns evidence.

## Use Ouro

Verify the executable first. Ouro must be available as `ouro` on `PATH` or
through `OURO_BIN`:

```sh
if [ -n "${OURO_BIN:-}" ]; then test -x "$OURO_BIN"; else command -v ouro; fi
"${OURO_BIN:-ouro}" version
```

Run the quality gate with structured output:

```sh
"${OURO_BIN:-ouro}" quality --root "$PWD" --json
```

Without `--stage` or `quality.profile`, Ouro runs `fast`. Use `--stage fast` or
`--stage complete` when a specific profile is required. Read the JSON fields
`status`, `run_path`, `result_path`, the aggregate `result`, and `summary`.
Inspect the returned `run_path` for per-gate results and diagnostics. Do not use
a mutable shared report path or infer a pass from free-form output. Preserve the
run path and summary in the handoff.

`PASS` and `PASS_WITH_WARNINGS` exit zero. Only `PASS`, together with inspection
of the per-gate results, satisfies a request to make the quality gate pass.
`PASS_WITH_WARNINGS` is not a pass. `FAIL`, `BLOCKED`, `NOT_CONFIGURED`,
`STALE`, `ERROR`, and `CANCELLED` exit nonzero. Inspect the structured status,
not only the exit code.

An assessment request alone does not authorize source changes or commits.

Available flows:

- **Inspect readiness:** run `ouro quality --root "$PWD" --plan --json`.
  Use `ouro doctor --root "$PWD" --json` for configuration and tool
  diagnostics. Neither command proves that project gates pass.
- **Assess:** run quality, inspect that run's artifacts, and report the result.
- **Remediate and reverify:** when asked to fix failures, validate findings
  against the source, make the smallest correct change, then run quality again.
  Preserve the requested profile, gates, thresholds, and exclusions.
- **Repair prerequisites:** missing tools and service failures are distinct from
  code findings. Do not report unavailable analyzers as passed. After repair, run
  quality again. For services, use `ouro services`; inspect `ouro help COMMAND`
  for arguments. Destructive or service-lifecycle actions still require the
  host's permissions.
- **Group older runs:** when artifact moves are authorized, use
  `ouro runs group`. Preview the moves with `--dry-run`. Preserve the newest runs
  with `--keep`.

## Initialize

Ouro reads `.ouro/config.yaml` from the target repository. Check for the file
before running quality:

```sh
test -f "$PWD/.ouro/config.yaml" || "${OURO_BIN:-ouro}" init --root "$PWD"
```

`ouro init` detects language components and external tools. It selects the
`fast` profile by default, even when CodeQL or SonarQube is available. Add
`--level fast` or `--level complete` only when a specific profile is requested.

Use `--force` only when the tool environment changed, for example after
installing CodeQL or exporting `SONAR_HOST_URL` and `SONAR_TOKEN`. It refreshes
detected integrations and keeps explicit settings.

Do not overwrite an invalid existing configuration. Report the load error and
stop. Do not refresh configuration or change the profile merely to obtain a
pass.

## When Ouro detects no component

Ouro plans gates from components. A component needs one of these inputs:

- A build manifest in the component root, such as `go.mod`, `Cargo.toml`,
  `pyproject.toml`, `package.json`, `CMakeLists.txt`, `pom.xml`, `build.gradle`,
  or a single `.sln` or `.csproj`.
- At least two source files of the same language in the component root.

One source file without a manifest is a stray file. Ouro does not create a
component from it.

Read the plan to see the cause:

```sh
"${OURO_BIN:-ouro}" quality --root "$PWD" --plan --json
```

- `no-language-components`: no component was detected at all.
- `component-needs-more-evidence`: one source set was dropped by the threshold.
  The gap names the language, the root, and the file count.
- `unsupported-language`: Ouro detected a language it has no profile for.
- `configured-language-not-detected`: the configuration names a language that
  the tree does not evidence.

When configuration changes are authorized, use the smallest real fix:

1. Add the build manifest that the project actually uses. Do not create a
   manifest only to obtain a pass.
2. Add a second source file only when the project really has one.
3. For a repository without a standard build, configure a project-defined gate.
   See the next section.

Report the remaining scope gap. Never claim coverage for a language that stays
undetected. A project with no component produces `NOT_CONFIGURED`, which is not
a pass. Do not describe the quality gate as passed or blocked by code.

## Project-defined gates

When the repository has no standard build or Ouro does not model the tool,
declare the real check in `.ouro/config.yaml` under the stage list:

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
and run even when no language component is detected.

Configure them only to make the project's real checks deterministic. Never use
them to bypass, weaken, or hide existing gates.

## Install missing tools

`ouro quality` exits with exit code 10 when a needed tool is absent, and it runs no
gate. Exit code 1 means a gate failed. Exit code 2 means a usage error. The
message lists each missing tool and its gates. `--plan` reports the same missing
tools without a run.

1. Run `"${OURO_BIN:-ouro}" quality --root "$PWD" --plan --json` to see every
   missing tool.
2. Ask the user which option to use. Do not choose without approval.
3. `--install-missing` installs only the tools that Ouro can install:
   `golangci-lint`, `ruff`, `gremlins`, `govulncheck`, and `pip-audit`. It uses
   `~/.ouro/tools`, or `<project>/.ouro/tools` when the home directory is not
   writable. All projects share `~/.ouro/tools`. A tool on `PATH` wins. Ouro
   checks the SHA-256 of each downloaded archive against
   `internal/provision/tools.lock.json`. A failed install exits with code 1 and
   runs no gate. Report the failure. Do not install the tool by another route.
4. `--skip-missing` runs the gates that can run. A skipped required gate gives
   `BLOCKED`, which is not a pass. Report each skipped gate.
5. Use only one of the two flags. Neither works with `--plan` or `--item`.

Ouro never installs CodeQL, Sonar, language toolchains (`go`, `python3`,
`cargo`, `node`, `dotnet`, `java`, `cmake`), build tools (`mvn`, `gradle`), or
other analyzers (`cppcheck`, `clang-tidy`, `mypy`, `eslint`) and project
dependencies. For those, the message gives guidance. Install the tool, then run
quality again.

## Quality → fix → quality

1. Verify the executable and initialize only if configuration is absent (see
   Initialize).
2. Run the configured quality profile, or the explicitly requested `--stage`,
   with `--json`. For a single-item task, use `--item NAME` instead of running
   the entire profile (see below).
3. Read `status` and inspect the returned run's per-gate results and diagnostics.
4. For an assessment-only request, report the result without changing files.
   When remediation is authorized, fix the underlying code, configuration, tool,
   or service issue with the smallest justified change.
5. Run Ouro quality again with the same profile and item selection, if any,
   in a new run directory.
6. Continue authorized remediation until `PASS`; if a concrete blocker remains,
   report the exact failing gate, attempted repair, and missing prerequisite.
   Never describe a blocked or warning-bearing result as a pass.

## Gitignored files

Gitignored files and directories (for example `.venv/`, `node_modules/`, or
local reference projects) are outside the quality gates. They MUST NOT be
discovered as components, formatted, checked, tested, scanned, or audited, and
this includes everything inside an ignored directory.

Ouro builds its component list and runs gates from the files Git does not
ignore. Before running Ouro, confirm that any custom gate, command, or Sonar
properties file the project configures also excludes ignored paths. If the
configured gates cannot enforce this boundary, report the blocker instead of
running them. Never remove ignore rules, force-include ignored files, or
direct a tool at an ignored path to obtain a pass.

## Verification boundary

To check whether source, configuration, tool, or service changes worked, rerun
`"${OURO_BIN:-ouro}" quality --root "$PWD" --json`, keeping the same requested
`--stage` and `--item` selection when applicable. Each rerun must create a new
run directory. A single-item fix can be verified with `--item NAME`; it does
not require running unrelated gates.

Do not bypass Ouro by invoking underlying test, lint, coverage, scanner, or audit
commands directly, or querying analyzer/service endpoints to verify a fix. Do not
manually submit scans or poll background tasks. Ouro owns gate execution and
collection of their results.

Reading source and logs for diagnosis is allowed; it is not verification.
Read-only readiness commands are not substitutes for a completed quality run.
If Ouro's artifacts omit necessary diagnostics, report that evidence gap rather
than constructing a parallel verification path. Only a completed new Ouro run
can establish the result after a change; previous artifacts describe the prior state.

## Run a single item (Ouro 0.1.2+)

First list the project's available items without running gates:

```sh
"${OURO_BIN:-ouro}" quality --root "$PWD" --item --json
```

Read the returned `items` array and use the exact name, including case.
There are no aliases. Listing includes applicable items across all configured
stages, even if an executable is missing; it does not prove readiness or a pass.
For a request to analyze or fix one item, select only that item:

```sh
"${OURO_BIN:-ouro}" quality --root "$PWD" --stage complete --item sonar --json
"${OURO_BIN:-ouro}" quality --root "$PWD" --stage complete --item codeql --json
"${OURO_BIN:-ouro}" quality --root "$PWD" --item go-lint --json
```

Choose one command for the requested item, only if its name appears in the list.
Do not run all three. `go-lint` runs golangci-lint; `sonar` runs SonarQube.
The item must be enabled and applicable in the repository configuration
established by `ouro init`, and included in the selected stage. Use
`--stage complete` for CodeQL or SonarQube if the configured profile is `fast`.
Do not enable an unavailable item or change gate policy merely to obtain a pass.
If selection is rejected, report the configuration/stage mismatch.

Add `--plan --json` to the same selection to inspect readiness without execution.
For multiple items, repeat `--item` or use `--item codeql,go-lint`.
After an authorized fix, rerun the same item and stage with `--json` and inspect
the new run's status, results, and artifacts. Do not invoke the analyzer directly.

A targeted `PASS` proves only the selected items passed. Report that scope
explicitly. For a request to make the entire quality gate pass, targeted runs
can support intermediate fixes, but final verification must omit `--item` and
run the full requested profile. Never substitute a targeted pass for a full pass.

## Configure SonarQube

When configuration changes are authorized, the agent MAY create or edit
`.ouro/quality/sonarqube/sonar-project.properties` in the target repository.
Use it to configure the project key, organization, sources, tests,
inclusions/exclusions, and Go or JavaScript/TypeScript coverage report paths.
Do not change thresholds, exclusions, or gate policy merely to obtain a pass.

Ouro automatically loads this file; no separate scanner invocation is needed.
It takes precedence over a repository-root `sonar-project.properties`; the
files are not merged. Relative paths are relative to the repository root.
Scanner scratch data is kept separately in `.ouro/runs/<run-id>/analyzers/sonarqube/scanner/`.

Keep server and credential settings in `.ouro/config.yaml` and the configured
token environment, not in the properties file. Ouro owns scanner working
directory and branch/pull-request policy and forces `sonar.qualitygate.wait=false`
because it polls and reports the quality-gate result itself. After changing
properties, run a new Ouro quality execution with the same requested profile;
configuration changes alone do not prove a pass.

## Runtime prerequisite

The target host must provide the compiled `ouro` executable as `ouro` on `PATH`
or through `OURO_BIN=/absolute/path/to/ouro`. Never build, search, clone, or
install the source repository as a runtime fallback.

If `.ouro/config.yaml` is absent, initialize the target project as described in
Initialize. Do not overwrite an invalid existing configuration. Report the error
and stop.

## Artifact boundary

Keep all Ouro artifacts under the target repository's `.ouro/` directory.
Store run-specific reports, summaries, logs, diagnostics, and build scratch files
under the corresponding `.ouro/runs/<run-id>/` directory.
Never create loose files directly under `.ouro/`, except the managed `config.yaml`.
Preserve documented shared scanner state and caches under `.ouro/quality/`.
Preserve existing reusable tool environments, including `python-quality/`.
Do not write Ouro artifacts to the repository root, `.agent-work/`, or `/tmp`.
Do not move or delete existing artifacts without explicit approval.

Use `run_path`, `result_path`, and report paths from the CLI JSON response.
Read existing reports instead of saving duplicate CLI output.
For follow-up commands, create `logs/`, `diagnostics/`, or `scratch/` inside
that returned `run_path`. Use unique filenames and preserve existing run files.
Do not redirect or pipe command output to `.ouro/<name>.json` or `.ouro/<name>.log`.
If no run exists yet, keep command output in the session until the CLI returns
a run path. If a command fails, report its exit status and the diagnostic path.
Do not hide a failure with an output pipeline.

## Group older runs

When the user authorizes run grouping, use the following procedure.
Do not group runs automatically after a quality execution.

1. Preview the moves:

   ```sh
   "${OURO_BIN:-ouro}" runs group --root "$PWD" --dry-run
   ```

2. Inspect the proposed moves and skipped groups.
3. Apply the authorized moves:

   ```sh
   "${OURO_BIN:-ouro}" runs group --root "$PWD"
   ```

The defaults are `--size 10` and `--keep 2`.
Groups use folders such as `.ouro/runs/runs-001_010/`.
Every run number in a group must exist.
A group containing one of the newest `--keep` runs stays at the root.
Older run directories move intact, even without completion markers.
Incomplete runs remain incomplete. Grouping does not establish a quality result.
Duplicate run numbers and occupied destinations stop unsafe moves.
Use `--size N` or `--keep N` in both commands when different limits are requested.

Do not group runs while quality executions are active.
Do not run multiple grouping commands concurrently.
After grouping, inspect the group folders for moved artifacts instead of assuming their previous paths still exist.
Stored paths in `result.json` remain unchanged.
Ouro includes grouped runs in history, baseline selection, artifact retention, and run numbering.
