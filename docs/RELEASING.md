# Releasing

Pushing a tag like `v0.1.0` runs `.github/workflows/release.yml`, which:

1. checks that the repo is public, the tag is on `main` and `CHANGELOG.md` has notes for it, then lints and tests
2. builds five platforms, then installs and runs the npm package
3. drafts a GitHub release with the archives, checksums and changelog notes
4. publishes six npm packages, the main one last
5. publishes the GitHub release

A published version can't be replaced or reused, on npm or here.

## Each release

1. Pick the version. Before 1.0.0: raise the last number (0.1.0 to 0.1.1). Raise the middle one only when the notes have an Added or Removed heading.
2. In `CHANGELOG.md`, put `## [X.Y.Z] - YYYY-MM-DD` under an empty `## [Unreleased]`.
3. Run `make check` and `make package`, then commit and push to `main`. Wait for CI to pass.
4. Tag that commit and push only the tag:

   ```bash
   git tag -a vX.Y.Z -m "vX.Y.Z"
   git push origin vX.Y.Z
   ```

5. Watch the Release workflow, then check that `npm view @coastal-programs/makostudio-cli version` and `gh release view vX.Y.Z` show the new version.

## If a release fails

- A passing problem, such as npm being down: `gh run rerun <run> --failed`. Versions already on npm are skipped.
- A problem in the code or the workflow: fix it on `main` and release the next version. A rerun uses the tag's old code. Never move a tag.

## First-time setup

The repo must be public. npm can only trust a workflow for a package that already exists, so the first release uses a token:

1. Add an npm token that can publish to `@coastal-programs`: `gh secret set NPM_TOKEN`
2. Release the first version.
3. Let npm trust the workflow. This needs npm 11.15 or newer, `npm login` and two-factor authentication:

   ```bash
   for p in "" -darwin-arm64 -darwin-x64 -linux-arm64 -linux-x64 -win32-x64; do
     npm trust github "@coastal-programs/makostudio-cli$p" --file release.yml \
       --repo Coastal-Programs/makostudio-cli --env npm --allow-publish --yes
     sleep 2
   done
   ```

4. Remove the token: `gh secret delete NPM_TOKEN`
5. Release again within 2 days, because npm drops a trust setting that hasn't been used by then. A small fix release is enough.
6. On npmjs.com, set each package's Publishing access to "Require two-factor authentication and disallow tokens".

In the GitHub repo settings, turn on immutable releases, and add a tag ruleset for `v*` that blocks updates and deletions.

Sources: [npm trusted publishing](https://docs.npmjs.com/trusted-publishers), [npm trust](https://docs.npmjs.com/cli/v11/commands/npm-trust), [GitHub releases](https://docs.github.com/en/repositories/releasing-projects-on-github/managing-releases-in-a-repository), [immutable releases](https://docs.github.com/en/code-security/concepts/supply-chain-security/immutable-releases).
