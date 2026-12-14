# Releasing TicketPulse

Releases are cut from `main` by pushing a version tag. The [Release workflow](.github/workflows/release.yml) does the rest.

## Versions

TicketPulse follows [Semantic Versioning](https://semver.org/):

- **Patch** (1.2.**3**): fixes only. Safe to take without reading anything.
- **Minor** (1.**3**.0): new features and new migrations that upgrade existing data on their own. Existing settings keep working.
- **Major** (**2**.0.0): anything that needs the admin to act when upgrading, such as a removed setting, a changed environment variable, or a migration that can't be undone.

Pre-releases use a suffix, for example `v1.3.0-rc.1`. They publish only the exact version tag, never `latest` or the major/minor tags, and don't rebuild the docs site.

## Cutting a release

1. **Update `CHANGELOG.md`.** Rename `## [Unreleased]` to `## [X.Y.Z] - YYYY-MM-DD`, add a fresh empty `## [Unreleased]` above it, and update the compare links at the bottom. Write entries for people running TicketPulse, not for developers.
2. **Update the upgrade guide** (`docs/reference/upgrading.md`) if the release adds migrations, settings, environment variables, or anything an admin should know before upgrading. Give it a heading `## Upgrading to X.Y.Z`.
3. **Merge those changes to `main`** through a pull request.
4. **Tag and push** from an up-to-date `main`:

   ```bash
   git checkout main && git pull
   git tag -a vX.Y.Z -m "TicketPulse X.Y.Z"
   git push origin vX.Y.Z
   ```

## What the workflow does

1. Fails straight away if `CHANGELOG.md` has no `## [X.Y.Z]` section, before anything is published.
2. Runs the tests.
3. Builds amd64 and arm64 images and pushes them to `ghcr.io/tylerconlee/ticketpulse`, plus Docker Hub (`tylerconlee/ticketpulse`) when the `DOCKER_USERNAME` and `DOCKER_PASSWORD` secrets are set. A final release is tagged `X.Y.Z`, `X.Y`, `X` and `latest`.
4. Creates the GitHub release, titled "TicketPulse X.Y.Z", with the changelog section as its notes plus pull instructions.
5. Rebuilds the docs site from the tag.

## If something goes wrong

- **Missing changelog section:** add it on `main`, then move the tag: `git tag -d vX.Y.Z && git push origin :refs/tags/vX.Y.Z`, then tag and push again.
- **The image or release step failed:** fix the cause and re-run the failed jobs from the workflow run page. Re-running is safe; the release step updates an existing release instead of failing.
- **A bad release went out:** don't move or delete a published version tag, because people may already have pulled it. Release a patch (X.Y.Z+1) with the fix.

## First-time setup

- The first push to GitHub Container Registry creates the `ticketpulse` package. If it's private, make it public under the package's **Package settings > Change visibility** so others can pull it without signing in.
