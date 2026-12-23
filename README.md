# mako

A command line for [Mako Studio](https://my.makostudio.app). Make images, video and audio, manage your library and run workflows from a terminal, a script or an AI agent.

## Install

```bash
npm install -g @coastal-programs/makostudio-cli
```

It runs on macOS, Linux and Windows. The npm package needs Node.js 18 or newer. You can also download a build from [Releases](https://github.com/jakeschepis/makostudio-cli/releases), or run `make install` in a copy of this repo with Go installed.

## Sign in

```bash
mako auth login
mako doctor
```

Your browser opens. Check that the page shows the same code as your terminal, choose a workspace and click Approve. Over SSH, `mako` prints a link you can open on any device. Logins need the system keychain, so a Linux server without one can't log in yet.

Each login belongs to one workspace and lasts 90 days. Log in again to add another workspace, then switch with `mako auth use`, or add `--workspace <name>` to one command. `mako auth logout` disconnects this computer. You can also do that in Mako Studio under Settings, CLI access.

## Use it with Claude

Paste this into Claude Code:

```text
Set up Mako Studio for me.
1. Run: npm install -g @coastal-programs/makostudio-cli
2. Run: mako skill install
3. Run: mako auth login, and wait while I approve it in my browser
4. Read the skill file that step 2 printed, then run: mako doctor
Then tell me in plain words what I can make. Always show me the price before you make anything.
```

`mako skill install` saves a skill in `~/.claude/skills` that teaches Claude to use `mako`. For Codex, use `mako skill install --agent codex`, which saves it in `~/.agents/skills`. Add `--project` to save it in the current folder instead. Run it again after you update `mako`; `mako doctor` says when it is out of date.

The skill tells Claude to show the price and get a yes first, and to ask before it says anything about rights. Those are instructions, not a lock: an agent that can run commands can also add `--yes`.

## Make something

```bash
mako models --kind image -o table                 # which models there are
mako models <id>                                  # one model's settings and prices
mako image --prompt "a mug on a table" --dry-run  # only show the price
mako image --prompt "a mug on a table" --out ./mugs
mako video --model <model> --prompt "steam rises" --start-image ./mug.png
mako video captions ./clip.mp4
mako video edit join ./one.mp4 ./two.mp4 --transition crossfade
mako voiceover --script "Good morning" --out .
mako talk --character <id> --quote "Hi there" --image ./sam.png --confirm-face-rights
```

These show the price and ask before spending anything. Scripts have to pass `--yes`. Some models have no listed price, and `mako` says so.

A file on your computer is uploaded to your library first, but not with `--dry-run`. You can also pass a library key, such as `image:<id>` from `mako assets list`.

Ctrl-C stops waiting, not the job:

```bash
mako jobs list
mako jobs wait <id> --out .
```

To make several things at once, start each one with `--no-wait`, then give `mako jobs wait` all the IDs. One that fails doesn't stop the rest.

Using someone's face or voice, or a product's photos, needs its own flag, such as `--confirm-face-rights`. `--yes` never covers it.

## Manage your library

```bash
mako assets list --kind video --search "beach"
mako assets upload ./photo.png
mako assets download image:<id> --out .

mako characters create --name Sam --photo ./sam.png --confirm-face-rights
mako characters sheet build <id>
mako products preview https://example.com/mug
mako products import https://example.com/mug --confirm-product-rights

mako prompts list
mako prompts improve "a mug on a table" --model <model>
mako quotes create "Good morning" "Good night"
```

## Run workflows

`run` works for workflows with a List step.

```bash
mako workflows list
mako workflows run <id> --dry-run
mako workflows run <id> --out ./results
mako workflows status <id>
mako workflows export <id> > workflow.json
```

## Use it in scripts

Results go to stdout as JSON. Errors go to stderr as JSON, with a non-zero exit code. Add `-o table`, `-o text` or `-o csv` for other formats. Every command explains itself with `--help`, and `mako commands` lists them all as JSON.

An error has a message in `error`, and usually a `code`. The exit code says what kind it is:

| Exit | Meaning |
|---|---|
| 0 | Worked |
| 1 | Anything else |
| 3 | Wrong command, flag or setting |
| 4 | Log in again |
| 5 | Not found |
| 6 | Conflict, such as a workflow that changed |
| 7 | Too many requests |
| 8 | Couldn't reach Mako Studio, or it had a problem |
| 9 | `mako doctor` found a problem |
| 10 | Needs a yes to the price, or a rights flag |
| 11 | Billing, storage, or a missing or empty provider account |
| 12 | The job failed |
| 13 | Outcome unknown. Don't run it again: it may have been made, saved or paid for. For a job, use `mako jobs wait` or `mako jobs resume` |
| 130 | Stopped with Ctrl-C |

## Settings

| Variable | What it does |
|---|---|
| `MAKO_API_URL` | Mako Studio address for `mako auth login`, for example `http://localhost:3000` |
| `MAKO_CONFIG` | Full path to the settings file (`.json`). Default: `~/.config/mako/config.json` |

`MAKO_API_URL` doesn't move a saved login to another server. If it differs from the address the login was saved with, commands stop with an error. Unset it, or run `mako auth login` for the new address.

Logins are kept in the system keychain, never in the settings file. That file holds each saved workspace's ID, name, address and computer name, and which workspace is current.

Before `mako` sends a job, it saves it in a `runs` folder beside the settings file, so a lost answer can't lead to paying twice. Each file holds the server address, workspace ID, user ID, job kind and full input, including your prompt text, but never your login. Only your user account can read it. The file is removed once Mako Studio accepts or refuses the job. If no clear answer comes back, it stays: `mako jobs resume` lists these runs for the current login, and `mako jobs resume <run>` finishes one. From then on the file is only removed once there is a job, or when you add `--discard`, which doesn't stop a job that did start. `mako workflows run` doesn't use this folder.

## Licence

[MIT](https://github.com/jakeschepis/makostudio-cli/blob/main/LICENSE)
