#!/bin/sh
# helper script to run only the REST API E2E tests against a local build of the bot.
# Uses its own database, so db/gorm.db is left alone. Needs a valid GROCER_BOT_TOKEN.
set -x
set -e
export GROCER_BOT_DSN=db/e2e_api.db
rm -f main "$GROCER_BOT_DSN"
go build -o main
./main &
bot_pid=$!
trap 'kill $bot_pid 2>/dev/null; rm -f main' EXIT

# Wait for the bot before seeding: it creates the database and the api_clients table
# on startup. The API only starts after migrations, so once it answers the table exists.
i=0
until curl -s -o /dev/null http://localhost:8080/metrics; do
  if ! kill -0 "$bot_pid" 2>/dev/null; then
    echo "Bot exited before its API started. Is GROCER_BOT_TOKEN set and valid?"
    exit 1
  fi
  i=$((i + 1))
  if [ "$i" -ge 30 ]; then
    echo "Bot API did not start within 30s"
    exit 1
  fi
  sleep 1
done

make e2e_api_seed
E2E_API_HEADER="Basic ZTJlLWFwaTplMmUtYXBpLXNlY3JldA==" make e2e_api
