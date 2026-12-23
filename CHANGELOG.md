# Changelog

## [Unreleased]

### Added

- `mako auth` (`login` by approving in your browser, `logout`, `status`, `use`), `mako doctor`, `mako models` and `mako version`.
- `mako assets`: `list`, `download`, `upload`, `delete`, `deleted`, `restore` and `storage`.
- `mako characters` and `mako products`: `list`, `get`, `create`, `update`, `delete`, `made-with` and `sheet`. Characters also have `voice`, and products `preview` and `import` from a link.
- `mako prompts`: `list`, `improve`, `create`, `rename` and `delete`.
- `mako quotes`: `list`, `create`, `update` and `delete`.
- `mako image`, `mako video` (also `edit`, `captions`, `swap`, `upgrade` and `last-frame`), `mako voiceover`, `mako talk` and `sheet build`. They show the price and ask first, and `--dry-run` only shows the price.
- `mako jobs`: `list`, `get`, `wait` and `resume`, which picks up a run whose answer got lost without paying twice.
- `mako workflows`: `list`, `get`, `export`, `import`, `update`, `delete`, `run`, `status`, `resume` and `stop`.
