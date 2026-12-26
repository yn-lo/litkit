# litkit

An academic writing toolkit for Chinese researchers: cross-source search, standards-compliant citations, manuscript typesetting, and AI-writing compliance gates.

[**English**](README.en.md) | [中文](README.md)

## Overview

litkit is a Go-based paper toolkit (Go 1.26 / cobra / SQLite) with a CLI-only interface, **designed for nursing and clinical medical research** — covering the full workflow from literature search and library management to data statistics and writing. Medical students can use it too; wet-lab basic-science disciplines (e.g., biochemistry) are out of scope. Built for AI agents and command-line users:

- **Cross-source search** queries arXiv, PubMed, Semantic Scholar, OpenAlex, Crossref and DOAJ by default and merges duplicates. Try `-s crossref,doaj` for Chinese-language literature.
- **Library ingestion**: resolve metadata by DOI / PMID / arXiv / title; `lib add --doi` resolves and stores; local SQLite library management.
- **Full-text fetch**: by citeKey / DOI — Unpaywall OA first → optional Sci-Hub fallback; PDF and text cached. Only a matching download from the same library can be reused or removed.
- **Standards-compliant citations**: CSL rendering (embedded citeproc-js); built-in GB/T 7714—2025 / APA / IEEE, custom `.csl` supported; export BibTeX / RIS / text.
- **Manuscript typesetting**: resolves `[@citeKey]` placeholders via the selected CSL style; `--preview` produces an independent debug/draft view, `--docx` converts to Word.
- **Compliance gate**: mechanical rule checks (language / structure / statistics / punctuation / citations / prose / word counts) across three `verify` modes; `fix` auto-corrects the fixable ones.

**AI-first**: responses default to the minimal field set AI needs (citeKey / title / firstAuthor / year / abstract); full metadata is fetched on demand; the CLI outputs JSON consumable by AI shells.

## Project Principles

- **AI-first, noise-reduced**: interface design optimizes for low context noise above all.
- **CLI-only interface**: every feature is reachable through CLI commands.
- **Abstracts by default**. Search filters out papers without abstracts unless explicitly included. PDF download and extraction are available through `fetch`.
- **Free-first**: all sources are public open APIs; no mandatory API keys; keys live in `.env` (gitignored), never hardcoded.
- **Interface sync**: every new CLI feature is mirrored in the API docs api.md.

## Defaults and opt-ins

Search and import require abstracts by default. `search --keep-no-abstract` displays missing-abstract results without saving those entries. Use `--allow-no-abstract` with `search`, `lib add` or `manuscript` to allow saving them. Only `fetch` retrieves full text. Mark supplied abstracts as `original`, `manual` (default) or `ai` via `abstractSource`. Missing and AI-generated abstracts are excluded from scoring.

Use `search --record query.json` to save each source’s query parameters, window, filter counts and errors alongside the results in a new file. Works with `--no-store`. Check `warnings` and `errors`. Search exits with code 3 on partial failure and 1 if all sources fail.

`verify --strict` returns 1 when manual review is needed. `manuscript --strict` returns 1 without writing files on unresolved references. Global `--json-errors` emits command errors as JSON on stderr.

Both `verify` and `fix` require a unique project spec. Standalone files can use a built-in preset. Use `--mode chapter` for a single chapter or `verify --aggregate` for chapters in reading order. Check `scope.rules` and `scope.skipped`. An empty rule set, unverified endnotes, low scores and model disagreement require manual review.

Run `fix --dry-run` to compare lines and `fix --backup` to save the original before editing. Ambiguous citations stay in place and appear in `review`. Use `manuscript --clusters` for citation locations and `unresolvedDetails` to find broken or unresolved markers by line and column. With `--keep-references`, check numbering and appendix citations against the existing bibliography.

Use `export --keys Aaa,Bbb --strict` to require all requested records. When combining projects, supply full metadata and resolve key conflicts first. BibTeX and RIS omit manual and AI summaries and abstracts of unknown origin. Check `omittedAbstracts` for the affected entries.

## Features

| Capability             | Description                                                                                                               |
| ---------------------- | ------------------------------------------------------------------------------------------------------------------------- |
| Cross-source search    | 6 default sources and 2 optional sources, `-s` filter / `-n` per-source count / `--mode tiab\|full` / `--years N` / `--since YEAR` / `-y YEAR` / `--exclude` |
| Source list            | `sources` lists the registered search sources and their rate limits                                                       |
| Metadata lookup        | `metadata doi\|pmid\|arxiv\|title <id>` (query only); `lib add --doi <DOI>` resolve and store                            |
| Full-text fetch        | `fetch <citeKey\|doi>`: Unpaywall OA → optional Sci-Hub fallback; PDF to disk + full-text cache (zero network on re-fetch)         |
| Citations              | `export <papers.json> -f bibtex\|ris\|text`; CSL styles GB/T 7714—2025 / APA / IEEE / custom `.csl`                       |
| Manuscript typesetting | `manuscript <draft.md> [-s style]`: `[@citeKey]` → `[1]`/`(Author, Year)`; `--preview` / `--docx` / `-o`                   |
| Style management       | `styles list\|show\|export`; user styles in `WORK_DIR/styles/*.csl`                                                        |
| Compliance gate        | `lint init` scaffolds constraints; `verify --mode chapter\|draft\|final` (lang × type × mode filtering); `--report citation-refs` LLM citation scoring; `fix` auto-corrects fixable rules |
| Rule inspection        | `rules` lists all rules (ID / category / langs and paper types / verification method A·S·M)                                |
| Library management     | `lib add\|get\|list\|search\|rm\|stats\|path`                                                                              |

## Sources

No single search engine — combine public open sources by role:

- **Metadata backbone**: OpenAlex, Semantic Scholar, Crossref (lookup, enrichment; also a Chinese-language search source)
- **Chinese-language corpus**: Crossref, DOAJ (Chinese keywords hit Chinese titles/abstracts)
- **Discipline sources**: arxiv (preprints), PubMed (biomedical), bioRxiv / medRxiv (life-science preprints)
- **Full-text channels**: Unpaywall (OA resolution, needs an email) → Sci-Hub (fallback, use at your own discretion)

The defaults cover three years and five results per source for exploratory searches. Sources may omit abstracts or limit requests. Use `-s biorxiv,medrxiv` to filter recent batches only. Check the published version linked by a preprint’s `publishedDoi` separately before citing it. Sci-Hub is disabled by default. Review access policies before enabling it.

## Environment Variables

All configuration is read from the `.env` in the current directory (customizable via `LITKIT_ENV_FILE`; discovery order is `LITKIT_ENV_FILE` > `LITKIT_WORK_DIR/.env` > current directory `.env`, with process environment variables taking precedence; **no search through parent directories**); **no API key is required**. litkit does not read a global `.env`: each project generates and maintains its own via `litkit init`:

| Variable                                             | Description                                                                           |
| ---------------------------------------------------- | ------------------------------------------------------------------------------------- |
| `LITKIT_WORK_DIR`                                  | Working directory (defaults to the current directory; no parent inheritance)                           |
| `LITKIT_ENV_FILE`                                  | Optional; explicit `.env` path                                                        |
| `LITKIT_LANG`                                      | Default writing language (zh / en, default zh)                                        |
| `LITKIT_HTTP_TIMEOUT_MS` / `LITKIT_HTTP_RETRIES` | Optional; per-request timeout (default 15000 ms) / retries for GET requests without a body on 429/503 or transient network errors (default 2 per category)  |
| `LITKIT_PROXY_URL`                                 | Optional proxy for all requests (http/https/socks5/socks5h). Invalid settings block network access and leave local commands available. |
| `LITKIT_SEMANTIC_SCHOLAR_API_KEY` | Optional Semantic Scholar search key |
| `LITKIT_PUBMED_API_KEY` / `LITKIT_OPENALEX_API_KEY` | Optional PubMed and OpenAlex keys for search and metadata lookup |
| `LITKIT_CONTACT_EMAIL` | Optional contact email shared with PubMed, Crossref and OpenAlex for search and metadata lookup |
| `LITKIT_DEFAULT_MAX_RESULTS` / `LITKIT_DEFAULT_RECENT_YEARS` / `LITKIT_DEFAULT_SEARCH_MODE` / `LITKIT_SEARCH_TIMEOUT_MS` | Optional; search defaults: per-source count (5) / recent years (3) / search mode (tiab) / search timeout |
| `LITKIT_SEARCH_SOURCES` / `LITKIT_SEARCH_EXCLUDE_SOURCES` | Optional; default source allowlist / exclusions (comma-separated; overridden by explicit `-s`, unknown names warn and are ignored) |
| `LITKIT_UNPAYWALL_EMAIL`                           | Optional; Unpaywall requires an email (OA channel is skipped without it)              |
| `LITKIT_SCI_HUB_URL` / `LITKIT_FETCH_DOWNLOAD_DIR` | Optional; Sci-Hub mirror (disabled unless configured) / PDF download directory (default `WORK_DIR/downloads`) |
| `LITKIT_LLM_API_KEY` / `LITKIT_LLM_BASE_URL` / `LITKIT_LLM_TIMEOUT_MS` | Optional; LLM citation-scoring credentials, endpoint and per-call timeout (default 30000 ms). API keys must come from environment variables; plaintext `api_key` in `.litkit/verifier_models.json` is rejected. `LITKIT_LLM_API_KEY_<MODEL_ID_UPPERCASE>` overrides the global value per model |

See [`app/.env.example`](app/.env.example) for the full list with inline comments.

## Installation

### Windows (installer, recommended)

Download `litkit-<version>-windows-amd64-setup.exe` from [Releases](https://github.com/yn-lo/litkit/releases) (choose `arm64` on ARM64 machines) and run it:

- Installs per-user to `%LocalAppData%\Programs\litkit` without administrator rights;
- Adds `litkit` to the current user's `PATH`;
- Configuration is per-project: run `litkit init` in a project to generate its `.env` (API keys, proxy); no global config is created;
- **Upgrade**: run the newer installer over the old one; the library and config are preserved;
- **Uninstall**: removes the `PATH` entry and leaves existing project `.env` files and libraries untouched.

Verify with `litkit --version` in a new terminal. Delete any old `litkit.exe` left inside project folders, since Windows prefers the current directory over `PATH`.

> Upgrading from v1.1.0 or earlier: the old global `%AppData%\litkit\.env` is no longer read; run `litkit init` again inside each project. The project `.env` may contain secrets — make sure it is listed in the project `.gitignore`.

### Other platforms

Download the prebuilt binary for your platform from [Releases](https://github.com/yn-lo/litkit/releases) (Linux / macOS × amd64 / arm64), extract it, and add it to your `PATH`.

Build from source (requires Go 1.26+):

```bash
cd app && go build -o litkit ./cmd/litkit
```

## Quick Start

Use `litkit spec show`, `litkit spec validate` and `litkit spec diff` to inspect the active writing requirements. Preview updates with `litkit init --refresh --dry-run`. Local template edits are preserved by default.

For example, `litkit init --type empirical --lang en --subtype cohort --study-facts` adds an optional research facts file. The journal name is metadata. Manuscripts and text exports use `-s` first, then `citation.style`. Book and proposal templates currently support Chinese only.

> First time here? `QUICKSTART.txt` (Chinese, plain text) is a step-by-step guide for beginners; it ships with the installer and release archives.

```powershell
# Run in the project root
litkit init                                            # 1. Interactive wizard (work dir / type / language / journal); creates project .env + .litkit/
litkit search "retrieval augmented generation" -n 3    # 2. Cross-source search (JSON out)
litkit lib add --doi 10.5555/3295222.3295349           # 3. Resolve DOI and store
litkit fetch <citeKey>                                 # 4. Fetch full text (Unpaywall → optional Sci-Hub)
litkit manuscript draft.md --lang zh                   # 5. Typeset manuscript ([@citeKey] → [1][2])
litkit manuscript draft.md --preview                   # 5b. Preview copy for human review
litkit lint init --type empirical --lang zh            # 6. Scaffold writing constraints (for an existing work dir)
litkit verify chapter1.md --mode chapter               # 6b. Check one chapter
litkit fix chapter1.md --dry-run                       # 6c. Preview changes line by line
litkit verify draft.md --report citation-refs          # 6d. LLM citation-relevance scoring (needs model credentials)
```

## Interface & Documentation

- **CLI**: every command outputs JSON (`--full` prints full metadata); `litkit --help` is self-describing.
- Full interface contract (CLI / data model): [`.harness/specs/reference/api.md`](.harness/specs/reference/api.md).

| Doc                               | Location                                                                          |
| --------------------------------- | --------------------------------------------------------------------------------- |
| Requirements (PRD)                | [`.harness/specs/requirements/PRD.md`](.harness/specs/requirements/PRD.md)       |
| Architecture & data flow          | [`.harness/specs/architecture/`](.harness/specs/architecture/)                   |
| Interface spec (CLI / data model) | [`.harness/specs/reference/api.md`](.harness/specs/reference/api.md)             |
| Roadmap                           | [`.harness/specs/plans/roadmap.md`](.harness/specs/plans/roadmap.md)             |
| Conventions / gates               | [`.harness/specs/conventions/process.md`](.harness/specs/conventions/process.md) |

## Future Plan

> See [roadmap.md](.harness/specs/plans/roadmap.md) for detailed milestones. M1–M6 are released; M7 (local-library Chinese retrieval and phase-2 sources) and M8 (LLM citation-relevance scoring) are in progress — M8's core has landed (Scorer / ScorerEngine multi-model fan-out / cite-sentence extraction / `citation_scores` cache / `verify --report citation-refs`), with multi-model selection POC and human-labelled threshold calibration remaining. Directions beyond that:

- **Chart generation**: emit SVG directly (forest plots / PRISMA flow diagram / included-literature stats) from the local library.
- **Systematic review `litkit review`**: PRISMA workflow (search → dedup → screening → inclusion list → forest-plot data).
- **Statistical analysis**: run tests via wrapped R/Rscript (optional dependency); hand off data and read results back into the manuscript.
- **AI qualitative research**: LLM-assisted qualitative coding and thematic analysis (standalone command family).

## Development

```bash
# Full gate (gofmt → build → lint → vet → test → arch-check → sync)
powershell -File .harness/constraints/gate.ps1    # Windows
bash .harness/constraints/gate.sh                 # Linux/macOS
```

## Contributing

Requirements, design, and interface baselines live in [`.harness/specs/`](.harness/specs/); key requirements/nodes are developed TDD. Run the full gate before submitting (see [Development](#development)). All contributions are assumed to follow [Apache-2.0](LICENSE).

## License

[Apache-2.0](LICENSE). Copyright © 2026 [YnLo](https://www.ynlo.top/).
