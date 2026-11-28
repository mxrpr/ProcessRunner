#!/usr/bin/env bash
# Backs up the server's data while it runs: a consistent copy of runner.db (SQLite online backup, safe with WAL),
# checked with integrity_check, plus the process logs. secret.key is NOT copied: keep it apart from the backups.
# Usage: scripts/backup.sh <backup dir> [days to keep, default 14]   (DATA_DIR defaults to backend/data)
set -euo pipefail
data=${DATA_DIR:-$(dirname "$0")/../backend/data}
out=${1:?usage: scripts/backup.sh <backup dir> [days to keep]}
keep=${2:-14}
[[ -f $data/runner.db ]] || { echo "no $data/runner.db" >&2; exit 1; }
mkdir -p "$out"
ts=$(date +%Y%m%d-%H%M%S)
dest=$out/runner-$ts.db
(umask 077 && python3 -I - "$data/runner.db" "$dest" <<'EOF'
import sqlite3, sys
src = sqlite3.connect(f"file:{sys.argv[1]}?mode=ro", uri=True)
dst = sqlite3.connect(sys.argv[2])
src.execute("PRAGMA busy_timeout = 5000")
src.backup(dst)
ok = dst.execute("PRAGMA integrity_check").fetchone()[0]
dst.close()
src.close()
if ok != "ok":
    sys.exit(f"integrity_check of the backup failed: {ok}")
EOF
)
[[ -d $data/logs ]] && (umask 077 && tar -czf "$out/logs-$ts.tar.gz" -C "$data" logs)
find "$out" -maxdepth 1 \( -name 'runner-*.db' -o -name 'logs-*.tar.gz' \) -mtime +"$keep" -delete
echo "backup: $dest"
