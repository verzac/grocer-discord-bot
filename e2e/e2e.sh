#!/bin/sh
# helper script to run E2E tests against a local build of the bot
set -x
rm main
rm db/gorm.db
set -e
go build -o main
./main &
bot_pid=$!
trap 'kill $bot_pid 2>/dev/null; rm -f main' EXIT

set +e
make e2e
discord_exit=$?
make e2e_api_seed && E2E_API_HEADER="Basic ZTJlLWFwaTplMmUtYXBpLXNlY3JldA==" make e2e_api
api_exit=$?

if [ "$discord_exit" -ne 0 ] || [ "$api_exit" -ne 0 ]; then
  exit 1
fi
