#!/usr/bin/env bash
# Exercises scripts/lane-isolation.sh against throwaway git worktrees and a fake
# `docker` on PATH that keeps databases in a text file. Needs git and bash only;
# contacts no Docker daemon or PostgreSQL. Run: bash scripts/lane-isolation.test.sh
set -euo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
script="$repo/scripts/lane-isolation.sh"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
fail=0
check() { # check <description> <command...>
	local desc=$1; shift
	if "$@"; then echo "ok   - $desc"; else echo "FAIL - $desc"; fail=1; fi
}

mkdir -p "$work/bin"
cat >"$work/bin/docker" <<'FAKE'
#!/usr/bin/env bash
# Fake docker: databases live in $FAKE_DBS as "name<TAB>comment" lines.
echo "$*" >>"$FAKE_LOG"
case "$1 $2" in
	"image inspect") echo "sha256:fake-${5%%:*}" ;;
	"container ls") ;;
	"compose "*) ;;
	"exec -i")
		[[ -z ${FAKE_PSQL_DOWN:-} ]] || { echo 'Error response from daemon: container postgres is not running' >&2; exit 1; }
		sql=${*: -1}
		name=$(sed -E 's/.*(datname = |DATABASE )["'\'']([a-z0-9_]+)["'\''].*/\2/' <<<"$sql")
		case $sql in
			SELECT*) awk -F '\t' -v n="$name" '$1 == n { print "x" $2 }' "$FAKE_DBS" ;;
			CREATE*) printf '%s\t\n' "$name" >>"$FAKE_DBS" ;;
			COMMENT*) comment=$(sed -E "s/.* IS '(.*)'$/\1/" <<<"$sql")
				awk -F '\t' -v n="$name" -v c="$comment" 'BEGIN { OFS = "\t" } $1 == n { $2 = c } { print }' "$FAKE_DBS" >"$FAKE_DBS.new"
				mv "$FAKE_DBS.new" "$FAKE_DBS" ;;
			DROP*) [[ $name != "${FAKE_DROP_FAIL:-}" ]] || { echo "ERROR:  database \"$name\" is being accessed by other users" >&2; exit 1; }
			awk -F '\t' -v n="$name" '$1 != n' "$FAKE_DBS" >"$FAKE_DBS.new"; mv "$FAKE_DBS.new" "$FAKE_DBS" ;;
		esac ;;
	*) echo "fake docker: unexpected $*" >&2; exit 1 ;;
esac
FAKE
chmod +x "$work/bin/docker"
export PATH="$work/bin:$PATH" FAKE_LOG="$work/docker.log" FAKE_DBS="$work/dbs"
unset WORKTREE_DB_PASSWORD

fresh_project() { # fresh_project <dir> <lane dir...>: primary checkout plus linked worktrees
	local primary=$1; shift
	: >"$FAKE_DBS"; : >"$FAKE_LOG"
	git init -q -b dev "$primary"
	cp "$repo/docker-compose.worktree.yml" "$primary/"
	git -C "$primary" add docker-compose.worktree.yml
	git -C "$primary" -c user.name=t -c user.email=t@t commit -qm base
	for lane in "$@"; do git -C "$primary" worktree add -q -b "$lane" "$primary/.worktrees/$lane" dev; done
}
in_dir() { (cd "$1" && shift && "$@"); }

# keep:happy — two lanes get disjoint Compose projects, databases and hosts.
p="$work/happy"
fresh_project "$p" poe-414 pf2-POE-415
in_dir "$p/.worktrees/poe-414" "$script" setup >/dev/null
in_dir "$p/.worktrees/pf2-POE-415" "$script" setup >/dev/null
expected_dbs=$(printf '%s\n' \
	"profitofexile_lanepoe414	lane-isolation:$p/.worktrees/poe-414" \
	"profitofexile_lanepoe414_integration	lane-isolation:$p/.worktrees/poe-414" \
	"profitofexile_lanepf2poe415	lane-isolation:$p/.worktrees/pf2-POE-415" \
	"profitofexile_lanepf2poe415_integration	lane-isolation:$p/.worktrees/pf2-POE-415")
check "each lane creates its own dev and integration database, marked with its checkout" \
	test "$(cat "$FAKE_DBS")" = "$expected_dbs"
check "each lane's .env selects its own Compose project and integration database" \
	test "$(tail -n +2 "$p/.worktrees/poe-414/.env")$(tail -n +2 "$p/.worktrees/pf2-POE-415/.env")" = \
	"$(printf 'COMPOSE_FILE=docker-compose.lane.yml\nCOMPOSE_PROJECT_NAME=profitofexile-lanepoe414\nINTEGRATION_DB=profitofexile_lanepoe414_integration')$(printf 'COMPOSE_FILE=docker-compose.lane.yml\nCOMPOSE_PROJECT_NAME=profitofexile-lanepf2poe415\nINTEGRATION_DB=profitofexile_lanepf2poe415_integration')"
lane_compose="$p/.worktrees/poe-414/docker-compose.lane.yml"
check "the lane compose file names only lane containers, its own host and its own dev database" \
	test "$(grep -Eo 'container_name: [a-z0-9_]+|Host\(`[^`]+`\)|@postgres:5432/[a-z0-9_]+' "$lane_compose" | sort -u | tr '\n' ' ')" = \
	'@postgres:5432/profitofexile_lanepoe414 Host(`profitofexile-lanepoe414.dev.localhost`) container_name: profitofexile_lanepoe414_app container_name: profitofexile_lanepoe414_collector container_name: profitofexile_lanepoe414_desktop container_name: profitofexile_lanepoe414_frontend '
check "setup migrates the lane's dev database through the lane Compose project" \
	grep -qxF "compose --project-directory $p/.worktrees/poe-414 -p profitofexile-lanepoe414 --profile collector -f docker-compose.lane.yml run --rm -T app go run ./cmd/migrate up" "$FAKE_LOG"

# keep:regression — setup gives frontend the base-stack gate mounts (POE-437).
frontend_compose=$(awk '
	/^  frontend:$/ { frontend=1; next }
	frontend && /^  [^ ]/ { exit }
	frontend { print }
' "$lane_compose")
check "setup renders the frontend compatibility mounts for base-stack gates" \
	bash -c '
		rc=0
		for mount in ./frontend:/app ./.worktree/frontend_node_modules:/app/node_modules ./internal/trade/testdata:/internal/trade/testdata:ro; do
			grep -qxF "      - $mount" <<<"$1" || { echo "missing frontend mount: $mount"; rc=1; }
		done
		exit "$rc"
	' _ "$frontend_compose"

# keep:happy — a repeated setup reuses the lane's resources.
before=$(cat "$FAKE_DBS")
check "a second setup of the same lane succeeds" bash -c '(cd "$1" && "$2" setup) >/dev/null' _ "$p/.worktrees/poe-414" "$script"
check "a second setup creates no further database" test "$(cat "$FAKE_DBS")" = "$before"

# keep:happy — teardown removes exactly the lane's databases and generated files.
in_dir "$p/.worktrees/poe-414" "$script" teardown >/dev/null
check "teardown drops only that lane's databases" \
	test "$(cut -f1 "$FAKE_DBS" | tr '\n' ' ')" = 'profitofexile_lanepf2poe415 profitofexile_lanepf2poe415_integration '
check "teardown removes the lane's generated env and compose file" \
	bash -c '! ls -a "$1" | grep -qxE "\.env|\.env\.local|docker-compose\.lane\.yml|\.worktree"' _ "$p/.worktrees/poe-414"

# keep:happy — the full integration runner recreates the lane's integration
# database without the marker; the lane keeps owning it while its dev database is marked.
p="$work/recreated"
fresh_project "$p" poe-414
in_dir "$p/.worktrees/poe-414" "$script" setup >/dev/null
unmark_integration() { awk -F '\t' 'BEGIN { OFS = "\t" } $1 ~ /_integration$/ { $2 = "" } { print }' "$FAKE_DBS" >"$FAKE_DBS.new"; mv "$FAKE_DBS.new" "$FAKE_DBS"; }
unmark_integration
check "a repeat setup accepts the lane's recreated integration database" \
	bash -c '(cd "$1" && "$2" setup) >/dev/null' _ "$p/.worktrees/poe-414" "$script"
check "a repeat setup marks the recreated integration database as the lane's again" \
	grep -qxF "profitofexile_lanepoe414_integration	lane-isolation:$p/.worktrees/poe-414" "$FAKE_DBS"
unmark_integration
check "teardown drops the lane's dev and recreated integration databases" \
	bash -c '(cd "$1" && "$2" teardown) >/dev/null && test ! -s "$3"' _ "$p/.worktrees/poe-414" "$script" "$FAKE_DBS"

# keep:critical — a teardown whose integration DROP fails must keep the marked dev
# database; without it the unmarked integration database is refused forever and
# only a manual drop recovers the lane.
p="$work/drop-fails"
fresh_project "$p" poe-414
in_dir "$p/.worktrees/poe-414" "$script" setup >/dev/null
unmark_integration
check "teardown exits non-zero when the integration database cannot be dropped" \
	bash -c '! (cd "$1" && FAKE_DROP_FAIL=profitofexile_lanepoe414_integration "$2" teardown) >/dev/null 2>&1' _ "$p/.worktrees/poe-414" "$script"
check "a failed integration DROP leaves the dev database marked as the lane's" \
	grep -qxF "profitofexile_lanepoe414	lane-isolation:$p/.worktrees/poe-414" "$FAKE_DBS"
check "a repeat teardown after a failed integration DROP drops both databases" \
	bash -c '(cd "$1" && "$2" teardown) >/dev/null && test ! -s "$3"' _ "$p/.worktrees/poe-414" "$script" "$FAKE_DBS"

# keep:critical — teardown in the main checkout would drop data; it must refuse.
p="$work/main"
fresh_project "$p" poe-414
printf 'profitofexile\t\nprofitofexile_integration\t\n' >"$FAKE_DBS"
check "teardown in the main checkout exits non-zero" bash -c '! (cd "$1" && "$2" teardown) 2>/dev/null' _ "$p" "$script"
check "teardown in the main checkout issues no DROP and stops no containers" \
	bash -c '! grep -Eq "DROP|compose" "$1"' _ "$FAKE_LOG"

# keep:critical — a database marked by someone else (v1 guarded lane, another
# directory with the same slug) is never shared by setup nor dropped by teardown.
for action in setup teardown; do
	p="$work/foreign-$action"
	fresh_project "$p" poe-414
	printf 'profitofexile_lanepoe414\tpipeforge-allocation:other\n' >"$FAKE_DBS"
	check "$action refuses a dev database owned by another allocation" \
		bash -c '! (cd "$1" && "$2" "$3") 2>/dev/null' _ "$p/.worktrees/poe-414" "$script" "$action"
	check "$action leaves the foreign database and its marker unchanged" \
		test "$(cat "$FAKE_DBS")" = "$(printf 'profitofexile_lanepoe414\tpipeforge-allocation:other')"
	check "$action runs no migration, DROP or COMMENT against it" \
		bash -c '! grep -Eq "DROP|COMMENT|migrate" "$1"' _ "$FAKE_LOG"
done

# keep:critical — with postgres unreachable, teardown must not report the lane's
# databases removed: lane-close cleanup trusts that result and the databases leak.
p="$work/psql-down"
fresh_project "$p" poe-414
in_dir "$p/.worktrees/poe-414" "$script" setup >/dev/null
rc=0
out=$(cd "$p/.worktrees/poe-414" && FAKE_PSQL_DOWN=1 "$script" teardown 2>&1) || rc=$?
check "teardown exits non-zero when psql cannot read the lane databases" test "$rc" -ne 0
check "teardown keeps the lane's env files when psql cannot read the lane databases" \
	test -f "$p/.worktrees/poe-414/.env" -a -f "$p/.worktrees/poe-414/.env.local"
check "teardown prints no removal when psql cannot read the lane databases" \
	bash -c '! grep -q "removed" <<<"$1"' _ "$out"

# keep:critical — an unmarked integration database beside an absent dev database
# belongs to another runner (a leased v1 lane with the same slug); claiming it
# lets two runners reset one database, and a later teardown drops it.
for action in setup teardown; do
	p="$work/unmarked-$action"
	fresh_project "$p" poe-414
	printf 'profitofexile_lanepoe414_integration\t\n' >"$FAKE_DBS"
	check "$action refuses an unmarked integration database when the lane has no dev database" \
		bash -c '! (cd "$1" && "$2" "$3") 2>/dev/null' _ "$p/.worktrees/poe-414" "$script" "$action"
	check "$action leaves the unmarked integration database unchanged and creates no database" \
		test "$(cat "$FAKE_DBS")" = "$(printf 'profitofexile_lanepoe414_integration\t')"
	check "$action issues no CREATE, COMMENT or DROP when it refuses the unmarked database" \
		bash -c '! grep -Eq "CREATE|COMMENT|DROP" "$1"' _ "$FAKE_LOG"
done

# Gitignored desktop test art (POE-543): created on disk, never committed.
art_dirs=(desktop/src-tauri/tests/fixtures/lab-gem-art desktop/src-tauri/tests/fixtures/merc-seed-art)
put_art() { # put_art <checkout> <file> <content>: writes <file> in both art directories
	local dir
	for dir in "${art_dirs[@]}"; do mkdir -p "$1/$dir"; printf '%s' "$3" >"$1/$dir/$2"; done
}
art_snapshot() { # art_snapshot <checkout> [find args...]: "dir/file checksum" lines
	local root=$1 dir; shift
	for dir in "${art_dirs[@]}"; do
		(cd "$root/$dir" && find . -type f "$@" -exec sha256sum {} + | sed "s|  \./| $dir/|" | sort -k2)
	done
}

# keep:regression — a fresh lane lacked the main checkout's gitignored art, so the
# desktop fixture tests could not run in it (POE-543).
p="$work/art-copy"
fresh_project "$p" poe-543
put_art "$p" README.md main-readme
put_art "$p" first.png main-first
put_art "$p" second.png main-second
lane="$p/.worktrees/poe-543"
put_art "$lane" README.md lane-readme
in_dir "$lane" "$script" setup >/dev/null
check "setup gives the lane the main checkout's art in both fixture directories" \
	test "$(art_snapshot "$lane" ! -name README.md)" = "$(art_snapshot "$p" ! -name README.md)"
check "setup keeps the lane's own art README" \
	test "$(cat "$lane/${art_dirs[0]}/README.md")$(cat "$lane/${art_dirs[1]}/README.md")" = lane-readmelane-readme
for dir in "${art_dirs[@]}"; do printf lane-edited >"$lane/$dir/first.png"; done
before=$(art_snapshot "$lane")
in_dir "$lane" "$script" setup >/dev/null
check "a second setup keeps a copied art file the lane changed since the first setup" \
	test "$(art_snapshot "$lane")" = "$before"

# keep:critical — irreversible: a lane art file overwritten by the main checkout's
# same-named file, or removed by teardown, loses the lane's own bytes.
p="$work/art-keep"
fresh_project "$p" poe-543
put_art "$p" README.md main-readme
put_art "$p" shared.png main-shared
put_art "$p" only-main.png main-only
lane="$p/.worktrees/poe-543"
put_art "$lane" README.md lane-readme
put_art "$lane" shared.png lane-shared
in_dir "$lane" "$script" setup >/dev/null
expected_art=$(for dir in "${art_dirs[@]}"; do
	printf '%s %s/only-main.png\n' "$(printf main-only | sha256sum | cut -d' ' -f1)" "$dir"
	printf '%s %s/shared.png\n' "$(printf lane-shared | sha256sum | cut -d' ' -f1)" "$dir"
done)
check "setup copies the art the lane lacks and keeps the lane's same-named file" \
	test "$(art_snapshot "$lane" ! -name README.md)" = "$expected_art"
in_dir "$lane" "$script" teardown >/dev/null
check "teardown leaves the lane's art files in place" \
	test "$(art_snapshot "$lane" ! -name README.md)" = "$expected_art"

# keep:critical — irreversible: setup replacing a lane symlink at an art name loses
# its target, and setup aborting on it leaves the lane's migrations unrun.
p="$work/art-symlink"
fresh_project "$p" poe-543
put_art "$p" README.md main-readme
put_art "$p" linked.png main-linked
put_art "$p" other.png main-other
lane="$p/.worktrees/poe-543"
put_art "$lane" README.md lane-readme
for dir in "${art_dirs[@]}"; do ln -s ../missing-target.png "$lane/$dir/linked.png"; done
rc=0
(cd "$lane" && "$script" setup >/dev/null 2>&1) || rc=$?
check "setup succeeds when the lane holds a dangling symlink at an art name" test "$rc" -eq 0
check "setup leaves the lane's dangling art symlink pointing at its target" \
	bash -c 'for d in "${@:2}"; do [[ -L $1/$d/linked.png && $(readlink "$1/$d/linked.png") == ../missing-target.png ]] || exit 1; done' \
	_ "$lane" "${art_dirs[@]}"
expected_art=$(for dir in "${art_dirs[@]}"; do
	printf '%s %s/other.png\n' "$(printf main-other | sha256sum | cut -d' ' -f1)" "$dir"
done)
check "setup copies the other missing art beside the lane's art symlink" \
	test "$(art_snapshot "$lane" ! -name README.md)" = "$expected_art"

# keep:critical — silent: a main checkout without fetched art gives the lane none,
# and the desktop fixture tests then skip or fail with no pointer to the fetch.
p="$work/art-missing"
fresh_project "$p" poe-543
put_art "$p" README.md main-readme
lane="$p/.worktrees/poe-543"
put_art "$lane" README.md lane-readme
rc=0
out=$(cd "$lane" && "$script" setup 2>&1) || rc=$?
check "setup succeeds when the main checkout holds no art" test "$rc" -eq 0
check "setup names both art fetch targets when the main checkout holds no art" \
	bash -c 'grep -qF "make lab-gem-art" <<<"$1" && grep -qF "make merc-seed-art" <<<"$1"' _ "$out"

# keep:regression — a lane provisioned by the v1 guarded provisioner left setup at
# its guard before the art step, so it never got the main checkout's art (POE-543).
v1_token="io.pipeforge.allocation: $(printf v1 | sha256sum | cut -d' ' -f1)"
p="$work/art-v1"
fresh_project "$p" poe-543
put_art "$p" README.md main-readme
put_art "$p" first.png main-first
lane="$p/.worktrees/poe-543"
put_art "$lane" README.md lane-readme
printf 'services: {}\nlabels:\n  %s\n' "$v1_token" >"$lane/docker-compose.lane.yml"
rc=0
out=$(cd "$lane" && "$script" setup 2>&1) || rc=$?
check "setup of a v1-provisioned lane exits zero and reports the lane left unchanged" \
	bash -c '[[ $1 -eq 0 ]] && grep -qF "provisioned by the v1 guarded provisioner; left unchanged" <<<"$2"' _ "$rc" "$out"
check "setup gives a v1-provisioned lane the main checkout's art in both fixture directories" \
	test "$(art_snapshot "$lane" ! -name README.md)" = "$(art_snapshot "$p" ! -name README.md)"

# keep:critical — irreversible: teardown of a v1-provisioned lane must still refuse,
# and must not remove the lane's art bytes.
put_art "$lane" own.png lane-own
before=$(art_snapshot "$lane")
check "teardown of a v1-provisioned lane exits non-zero" \
	bash -c '! (cd "$1" && "$2" teardown) >/dev/null 2>&1' _ "$lane" "$script"
check "teardown of a v1-provisioned lane leaves the lane's art in place" \
	test "$(art_snapshot "$lane")" = "$before"

# keep:critical — irreversible: teardown copying main-checkout art into a lane it
# refuses to remove adds files the lane never asked for.
put_art "$p" added-later.png main-added
(cd "$lane" && "$script" teardown) >/dev/null 2>&1 || true
check "teardown of a v1-provisioned lane copies no new main-checkout art into the lane" \
	bash -c 'for d in "${@:2}"; do [[ ! -e $1/$d/added-later.png ]] || exit 1; done' _ "$lane" "${art_dirs[@]}"

# keep:critical — irreversible: setup writing through a lane art directory that is a
# symlink puts main-checkout art into the link target outside the lane.
p="$work/art-dir-symlink"
fresh_project "$p" poe-543
put_art "$p" README.md main-readme
put_art "$p" first.png main-first
lane="$p/.worktrees/poe-543"
mkdir -p "$work/art-link-target" "$lane/${art_dirs[0]%/*}"
ln -s "$work/art-link-target" "$lane/${art_dirs[0]}"
printf 'services: {}\nlabels:\n  %s\n' "$v1_token" >"$lane/docker-compose.lane.yml"
rc=0
(cd "$lane" && "$script" setup >/dev/null 2>&1) || rc=$?
check "setup succeeds when a lane art directory is a symlink" test "$rc" -eq 0
check "setup copies no art through a lane art directory symlink" \
	test -z "$(ls -A "$work/art-link-target")"

exit "$fail"
