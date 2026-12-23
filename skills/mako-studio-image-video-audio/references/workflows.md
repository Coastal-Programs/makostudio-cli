# Workflows

A workflow is a set of steps saved in Mako Studio. `mako` runs them. To build or change one, read [building-workflows.md](building-workflows.md) first.

```bash
mako workflows list -o table
mako workflows run <id> --dry-run
mako workflows run <id> --yes --out ./mako
```

- Only workflows with a List step run this way. Others run in the app.
- The price is in US cents, in `cents`. `pending` is how many steps will be made and `reused` how many already are. Tell the person the price in dollars and wait for a yes.
- Results that are already made are kept. `--all` makes and charges for everything again, so use it only when the person asks for that.
- `--draft` makes cheaper drafts where the model can.

`mako` sends the steps one by one, so it has to stay open until the end. A run can take a long time: run it in the background.

## If a run stops

```bash
mako workflows status <id>
mako workflows resume <id> --out ./mako
```

`resume` carries on at the price that was agreed, and never sends a step twice. Use it after a timeout or a dropped connection. Never start a new `run` instead.

If `status` shows a step as `started` or `"unknown": true`, that step may have been paid for. Look for its result with `mako assets list --batch <batch-id>`, tell the person, and let them choose. Don't use `--all` to get past it on your own.

If files couldn't be saved, the run itself is fine and `resume` can't fetch them. Use the command in the note on stderr: `mako assets download <key> <key> --out ./mako`.

To stop a run, use `mako workflows stop <id>`. Steps already sent still finish and are paid for.

## Changing workflows

```bash
mako workflows export <id> > workflow.json
mako workflows import workflow.json --name "Mug ads"
mako workflows update <id> --file workflow.json
```

`update --file` replaces every step and can't be undone. Export a copy first, then ask. Steps aren't checked until a run is priced, so do a `--dry-run` after a change.

`--confirm-media-rights` says that the person may use the voices and edit the people in the workflow. Ask first.
