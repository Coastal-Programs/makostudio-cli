# Errors

An error is one JSON object on stderr. Notes may come before it.

```json
{
  "error": "this needs a fal key. Add one in Settings, Connections",
  "code": "NO_API_KEY"
}
```

Use the exit code and `code`, not the wording. `requestId` helps Mako Studio support find the problem.

| Exit | Meaning | Do this |
|---|---|---|
| 0 | Worked | |
| 1 | Anything else | Read the message. `SAVE_FAILED` means it was made and paid for, but not saved here. For a job, use `mako jobs wait <id> --out ./mako`. For a workflow, use `mako assets download <key> --out ./mako` with the keys from the message |
| 3 | Wrong command, flag or setting | Fix it. See `--help` |
| 4 | Not logged in, or the login lacks a permission | Run `mako auth login` and wait for the person |
| 5 | Not found | Check the ID with the matching `list` command |
| 6 | Conflict, such as a workflow that changed | Look at it again before you try again |
| 7 | Too many requests | Wait as long as the message says |
| 8 | Couldn't reach Mako Studio, or it had a problem | Nothing was started. Try again in a minute, a few times at most. `SANDBOXED` means run the same command outside the sandbox, or with network access |
| 9 | `mako doctor` found a problem | Read the checks on stdout |
| 10 | Needs a yes to the price, or a rights flag | Ask the person. `RIGHTS_REQUIRED` is about permission, not price. `DECLINED` means they said no. `FACE_CONSENT_REQUIRED` means a character has no face permission saved, even if you already gave `--confirm-face-rights` for the clip. Ask the person whether that character's person agreed to their face being used. Only if they say yes, run `mako characters update <id> --confirm-face-rights`, then try again |
| 11 | Billing, storage, or a missing or empty provider account | Tell the person what to fix in Mako Studio. Don't retry |
| 12 | The job failed | Say why. After `CONTENT_POLICY`, don't try to get around it |
| 13 | Outcome unknown | Don't run it again. See below |
| 130 | Stopped with Ctrl-C | A job that had started keeps going. See `mako jobs list` |

## Exit code 13

Something may have been made, saved or paid for. Running the command again could pay for it or save it twice.

**`STILL_RUNNING`**: the job started, but `mako` lost touch with it. Pick it up:

```bash
mako jobs wait <id> --out ./mako
```

**`OUTCOME_UNKNOWN` after sending a job**: the answer got lost. The note on stderr names the run. This finds the job, or starts it at the price already agreed, and never pays twice:

```bash
mako jobs resume <run> --out ./mako
```

If that exits with 13 and `OUTCOME_UNKNOWN` too, the run is kept. Wait a minute and use the same `mako jobs resume <run>` again, a few times at most. Never go back to the first command.

`mako jobs resume` on its own lists the runs that never got an answer.

**`OUTCOME_UNKNOWN` from `mako prompts improve`**: there is no run to resume, and the new prompt can't be fetched. It may have been charged, so ask the person before you try again.

**`OUTCOME_UNKNOWN` from `mako products import`**: there is no run to resume, but the product may have been saved. Wait a minute, then look for it:

```bash
mako products list
```

If it is there, don't import it again. If it isn't, you can import it again, but with `--workflow` the wording may have been charged, so ask the person first.

**`OUTCOME_UNKNOWN` after saving or uploading something**: nothing was paid for, but it may have been saved. This is `mako assets upload`, `mako video last-frame`, `create` for a character, product or prompt, `mako workflows import`, or any command that was still uploading a file from this computer. Wait a minute, then look for it with the one that fits:

```bash
mako assets list --source uploaded --limit 10
mako characters list
mako products list
mako prompts list
mako workflows list
```

If it is there, use it and don't save it again. An uploaded file's `key` takes the place of the file in the command. If it isn't there, try again.

**`OUTCOME_UNKNOWN` from `mako products update`, `mako characters update` or `mako characters voice set`**: the file was uploaded, but the change to the item may not have been saved. The item being in the list proves nothing, because it was there before. Wait a minute, then look at the item itself:

```bash
mako products get <id>
mako characters get <id>
```

If the new photo or voice is there, it worked. If not, run the command again with the `file:` key from the note on stderr in place of the file, so it isn't uploaded twice.

**`OUTCOME_UNKNOWN` from a job that ended**: Mako Studio lost track of it. Look for the result:

```bash
mako assets list --limit 10
mako jobs list --limit 10
```

If it isn't there, tell the person it may have been charged and let them decide. Making it again needs a new price and a new yes.

**During a workflow**: see [workflows.md](workflows.md).
