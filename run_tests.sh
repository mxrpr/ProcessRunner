#!/usr/bin/env bash
# Runs all tests: backend (go vet + go test -race) and frontend (unit tests + build).
# Usage: ./run_tests.sh [backend|frontend]   (default: both)
set -euo pipefail
cd "$(dirname "$0")"
what=${1:-all}
fail=0

if [[ $what == all || $what == backend ]]; then
  echo "== backend"
  (cd backend && GOTOOLCHAIN=local go vet ./... && GOTOOLCHAIN=local go test -count=1 -race ./...) || fail=1
fi

if [[ $what == all || $what == frontend ]]; then
  echo "== frontend"
  (cd frontend && npx ng test --watch=false && npx ng build) || fail=1
fi

if ((fail)); then echo "FAILED"; exit 1; fi
echo "ALL PASSED"
