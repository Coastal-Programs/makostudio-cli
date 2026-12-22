# mako

A command line for [Mako Studio](https://my.makostudio.app), built for terminals, scripts and AI agents.

> In development. Signing in needs the access token support that is still being added to Mako Studio.

## Install

Needs Go 1.26 or newer (Go downloads the exact version it needs).

```bash
make install
```

## Sign in

Create a token in Mako Studio under Settings, CLI access, then paste it when asked:

```bash
mako auth login
mako doctor
```

For scripts and CI, set `MAKO_TOKEN` instead.

## Settings

| Variable | What it does |
|---|---|
| `MAKO_TOKEN` | Access token to use instead of a saved login |
| `MAKO_API_URL` | Mako Studio address for `mako auth login` and `MAKO_TOKEN`, for example `http://localhost:3000` |
| `MAKO_CONFIG` | Full path to the settings file (`.json`). Default: `~/.config/mako/config.json` |

`MAKO_API_URL` doesn't move a saved login to another server. If it differs from the address the login was saved with, commands stop with an error. Unset it, or run `mako auth login` for the new address.

Tokens are kept in the system keychain, never in the settings file. That file holds each saved workspace's ID, name, address and token name, and which workspace is current.

Before `mako` sends a job, it saves it in a `runs` folder beside the settings file, so a lost answer can't lead to paying twice. Each file holds the server address, workspace ID, user ID, job kind and full input, including your prompt text, but never the token. Only your user account can read it. The file is removed once Mako Studio accepts or refuses the job. If no clear answer comes back, it stays: `mako jobs resume` lists these runs for the current login, and `mako jobs resume <run>` finishes one. From then on the file is only removed once there is a job, or when you add `--discard`, which doesn't stop a job that did start. `mako workflows run` doesn't use this folder.
