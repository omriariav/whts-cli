# Releasing whts

## Prepare

1. Move the changes under `[Unreleased]` in `CHANGELOG.md` into a dated
   `[X.Y.Z]` section. Leave an empty `[Unreleased]` heading and update both
   comparison links. Set `version` in `.claude-plugin/plugin.json` to `X.Y.Z`.
   The CLI gets its version from Go build information.
2. GitHub CI is off. Check the exact commit to be tagged on a Mac with a
   temporary `HOME` and generated fixtures only. Both local checks must pass.
   Run `make ci` with Go 1.27 and `GOTOOLCHAIN=go1.26.0 go test -count=1 ./...`.
3. Check that the working tree is clean, the commit is on `main` and
   `vX.Y.Z` is unused locally and on `origin`. If the commit changed during
   the merge, repeat the checks on the landed commit.

## Publish after approval

1. Create an annotated tag on the checked commit with the message
   `whts vX.Y.Z`. Verify its target and push only that tag.
2. Create a GitHub release from the existing tag, titled `whts vX.Y.Z`.
   Use the changelog entry as the notes and point links to files at the tag.
   The release has no binary attachments.
3. Check the remote tag target and the published notes. Install with
   `go install github.com/omriariav/whts-cli/cmd/whts@vX.Y.Z` and check
   `whts --version` on the installed binary.
4. After each release, update the plugin copy in
   `omri-marketplace/plugins/whts` from that tag. This repository is the source.

## Recover

Install the previous good tag to roll back locally. For a published fix,
revert or correct the change and release a higher version. Leave the old
tag in place because the [Go proxy](https://proxy.golang.org/) can retain it.
If the version is harmful, [retract it](https://go.dev/ref/mod#go-mod-file-retract)
in the new version's `go.mod`. Update the marketplace copy from the fixed release.
