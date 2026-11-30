#!/bin/bash
# What does this sandbox let Git write? Run from the top folder of a project, inside the sandboxed Claude Code session:
#   bash sandbox-probe.sh
# It tries each write MACH could use to keep a ticket's work apart, prints "ok" or "REFUSED" with what was said, and removes
# everything it made (one folder, .factory/worktrees/_probe, and one ref, refs/mach/probe). It changes no branch and no file
# of yours. Paste the whole output back.

P=$(git rev-parse --show-toplevel 2>/dev/null) || { echo "Run this inside a Git project."; exit 1; }
cd "$P" || exit 1
D="$P/.factory/worktrees/_probe"
rm -rf "$D" 2>/dev/null
mkdir -p "$D" || { echo "REFUSED  cannot even make $D"; exit 1; }

try() {  # try "<what>" <command...>
  what=$1; shift
  said=$("$@" 2>&1); rc=$?
  if [ $rc -eq 0 ]; then echo "ok       $what"; else echo "REFUSED  $what :: $(echo "$said" | tail -1 | cut -c1-160)"; fi
  return $rc
}

echo "git $(git --version | cut -d' ' -f3-), $(uname -sr)"
echo "--- the project's own .git"
TREE=$(git rev-parse 'HEAD^{tree}')
try "write an object (commit-tree)"            sh -c "git commit-tree $TREE -p HEAD -m probe > '$D/commit'"
try "write a ref (update-ref refs/mach/probe)" sh -c "git update-ref refs/mach/probe \$(cat '$D/commit')"
try "write a new branch ref"                   sh -c "git update-ref refs/heads/mach-probe-branch \$(cat '$D/commit') && git update-ref -d refs/heads/mach-probe-branch"
try "create a new file in .git"                sh -c "touch .git/mach-probe && rm .git/mach-probe"
try "create a new folder in .git"              sh -c "mkdir .git/mach-probe-dir && rmdir .git/mach-probe-dir"
try "create a folder in .git/worktrees"        sh -c "mkdir -p .git/worktrees/mach-probe && rmdir .git/worktrees/mach-probe"
try "write .git/config"                        sh -c "git config mach.probe 1 && git config --unset mach.probe"

echo "--- a new .git under .factory/worktrees"
mkdir -p "$D/a"
try "make a folder named .git"                 mkdir "$D/a/.git"
try "write .git/HEAD in it"                    sh -c "echo 'ref: refs/heads/x' > '$D/a/.git/HEAD'"
try "write .git/index in it"                   sh -c "echo x > '$D/a/.git/index'"
try "write .git/config in it"                  sh -c "echo x > '$D/a/.git/config'"
try "write .git/objects/ in it"                sh -c "mkdir -p '$D/a/.git/objects/aa' && echo x > '$D/a/.git/objects/aa/bb'"
mkdir -p "$D/b"
try "make a FILE named .git (a gitfile)"       sh -c "echo 'gitdir: ../meta' > '$D/b/.git'"

echo "--- Git's files under another folder name (no .git in the path)"
mkdir -p "$D/meta"
try "write meta/HEAD"                          sh -c "echo 'ref: refs/heads/x' > '$D/meta/HEAD'"
try "write meta/index"                         sh -c "echo x > '$D/meta/index'"
try "write meta/config"                        sh -c "echo x > '$D/meta/config'"
try "write meta/hooks/x"                       sh -c "mkdir -p '$D/meta/hooks' && echo x > '$D/meta/hooks/x'"
rm -rf "$D/meta"

echo "--- no Git folder for the ticket at all: plain files, the project's .git, an index file of the ticket's own"
W="$D/plain"; mkdir -p "$W"
export GIT_INDEX_FILE="$D/plain.index"
try "read a commit into the ticket's own index" git read-tree HEAD
try "write the files out as plain files"        git --work-tree="$W" checkout-index -a -f
echo "probe" > "$W/mach-probe.txt"
try "stage a change from the plain folder"      git --work-tree="$W" add -A
try "see the change (diff --cached)"            sh -c "git --work-tree='$W' diff --cached --name-only HEAD | grep -q mach-probe.txt"
try "commit it to a ref without any checkout"   sh -c "git update-ref refs/mach/probe \$(git commit-tree \$(git write-tree) -p HEAD -m probe)"
unset GIT_INDEX_FILE

echo "--- a real Git worktree: made, then removed, each step on its own"
WT="$D/wt"
if try "git worktree add (detached, no checkout)"   git worktree add --no-checkout --detach "$WT" HEAD; then
  try "leave out .claude and .mcp.json, as MACH does" git -C "$WT" sparse-checkout set --no-cone '/*' '!.claude/' '!.mcp.json'
  try "write the files into it (reset --hard)"      git -C "$WT" reset -q --hard HEAD
  git -C "$WT" status --porcelain 2>/dev/null | head -5 | sed 's/^/         not written: /'
  ONE=$(cd "$WT" && find . -type f -not -name .git -not -path './.git/*' | head -1)
  if [ -n "$ONE" ]; then try "delete one ordinary file in it" rm -f "$WT/$ONE"; else echo "         no file was written, so deleting one was not tried"; fi
  try "git worktree remove --force"                 git worktree remove --force --force "$WT"
  [ -e "$WT" ] && try "delete its folder (rm -rf)"  rm -rf "$WT"
  [ -e "$WT" ] && { echo "         still there after rm -rf:"; find "$WT" -maxdepth 3 | head -8 | sed 's/^/           /'; }
  try "git worktree prune"                          git worktree prune
  ADMIN=$(git worktree list --porcelain | grep -c '^worktree ')
  echo "         worktrees Git still lists, the project itself included: $ADMIN"
  ls .git/worktrees 2>/dev/null | sed 's/^/         left in .git\/worktrees: /'
fi

echo "--- a plain folder: made, then deleted"
mkdir -p "$D/folder/sub" && echo x > "$D/folder/sub/file"
try "delete a plain folder under .factory/worktrees" rm -rf "$D/folder"

echo "--- cleaning up"
git update-ref -d refs/mach/probe 2>/dev/null
rm -rf "$D" 2>/dev/null
[ -e "$D" ] && echo "REFUSED  could not remove $D (delete it yourself)" || echo "ok       nothing left behind"
