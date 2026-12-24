# Changelog

## [Unreleased]

## [0.1.2] - 2026-12-24

### Fixed

- Asked to add a product from its web link, an agent could answer that `mako` doesn't take links. The agent skill now says to use `mako products preview` and `import`.
- With a spending budget, an agent could pay to redo a picture it didn't like. The agent skill now says a budget covers only what was asked for, and a redo or extra version needs a yes.

## [0.1.1] - 2026-12-24

### Fixed

- Inside Codex's default sandbox, `mako` said the login was missing and to log in again. It now says the sandbox is in the way (`SANDBOXED`).
- A lost answer after `products update`, `characters update` or `characters voice set` had uploaded a file now exits 13 instead of 8. Trying again could add the same photo twice.

### Changed

- The agent skill now covers adding products from photos (check what is already there, 30-character names, iPhone photos), pictures that keep the real product, and writing and saving prompts. It also tells agents to use Mako rather than their own image tool.
- The agent skill now explains how to build a workflow, how to use your own photos (in a video or a workflow), how to find the cheapest price, and that swap and talk ask about rights before the price. Run `mako skill install` again to get it.

## [0.1.0] - 2026-12-23

### Added

- `mako skill install`, which teaches Claude Code, Codex and other agents to use `mako`. `mako doctor` says when the skill is out of date.
- Exit codes that say what went wrong, from 3 to 13, and a `code` on errors. 13 means the outcome is unknown, so don't run the command again.
- `mako commands`, which lists every command, flag and example as JSON.
- `mako auth` (`login` by approving in your browser, `logout`, `status`, `use`), `mako doctor`, `mako models` (all of them, or one by ID) and `mako version`.
- `mako assets`: `list`, `download`, `upload`, `delete`, `deleted`, `restore` and `storage`.
- `mako characters` and `mako products`: `list`, `get`, `create`, `update`, `delete`, `made-with` and `sheet`. Characters also have `voice`, and products `preview` and `import` from a link.
- `mako prompts`: `list`, `improve`, `create`, `rename` and `delete`.
- `mako quotes`: `list`, `create`, `update` and `delete`.
- `mako image`, `mako video` (also `edit`, `captions`, `swap`, `upgrade` and `last-frame`), `mako voiceover`, `mako talk` and `sheet build`. They show the price and ask first, and `--dry-run` only shows the price and uploads nothing.
- `mako jobs`: `list`, `get`, `wait` (for one job or several) and `resume`, which picks up a run whose answer got lost without paying twice.
- `mako workflows`: `list`, `get`, `export`, `import`, `update`, `delete`, `run`, `status`, `resume` and `stop`.
