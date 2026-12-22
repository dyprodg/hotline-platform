# shellcheck shell=bash
# Sourced by scripts/smoke-compose.sh in the "checks" phase: every page of the
# workspace answers with the front end's index.html, deep links included.
echo "  workspace pages"
for page in / /wallboard /flow /crm /queues /agents /call-lab /report "/crm?customer=C-1007"; do
  status=$(curl -sS -o /tmp/hotline-page.html -w '%{http_code}' "http://127.0.0.1:8080${page}")
  if [[ "$status" != 200 ]] || ! grep -q '<div id="app">' /tmp/hotline-page.html; then
    echo "  ${page}: HTTP ${status}, not the front end"
    exit 1
  fi
done
rm -f /tmp/hotline-page.html
