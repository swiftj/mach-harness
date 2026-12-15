#!/bin/sh
# Before tagging a release: VERSION, the README, the release notes and the status file all name the same release.
# `make release-check` runs it, and so does the release workflow's first job, where a mistake costs a second and not
# a whole run. With a tag as its argument (v1.2.3), the tag must match VERSION too. Run from the repository's root.
set -u
tag=${1:-}
v=$(tr -d '[:space:]' < VERSION)
ok=1
say() {
    echo "release-check: $1" >&2
    ok=0
}

echo "$v" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$' || say "VERSION holds '$v', which is not a version like 1.2.3. Write the release's version there."
if [ -n "$tag" ] && [ "$tag" != "v$v" ]; then
    say "the tag $tag does not match VERSION ($v). Set VERSION to the release, commit, then tag that commit."
fi
grep -q "Status: $v\\." README.md || say "README.md's status line does not say $v. Change it to 'Status: $v.'"
grep -q "MACH_VERSION=$v " README.md || say "README.md's install command does not say MACH_VERSION=$v."
notes=docs/guides/RELEASE_NOTES_DRAFT.md
grep -q "^# MACH release notes: $v\$" "$notes" || say "$notes's title does not say $v."
grep -q "^## What changed in $v\$" "$notes" || say "$notes has no section '## What changed in $v'. Write what is new."
grep -q "Released:\\*\\* $v," docs/mach-next/NEXT.md || say "docs/mach-next/NEXT.md does not say 'Released: $v'."

if [ "$ok" = 1 ]; then
    echo "release-check: everything names $v"
else
    exit 1
fi
