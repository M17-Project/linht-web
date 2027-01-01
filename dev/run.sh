#!/bin/sh
# Runs linht-web on a computer, with a simulated radio and services that only
# exist in a folder: dev/run.sh [port]. The terminal and the files are real,
# so it listens on this computer only.
set -e
cd "$(dirname "$0")/.."
export LINHT_FAKE="${LINHT_FAKE:-${TMPDIR:-/tmp}/linht-web-dev}"
export PATH="$PWD/dev/bin:$PATH"
if [ ! -d "$LINHT_FAKE/units" ]; then
	mkdir -p "$LINHT_FAKE/units" "$LINHT_FAKE/update"
	while IFS='|' read -r name active enabled text; do
		d="$LINHT_FAKE/units/linht-$name.service"
		mkdir "$d"
		echo "$active" >"$d/active"
		echo "$enabled" >"$d/enabled"
		echo "$text" >"$d/description"
		[ "$active" = inactive ] || date +%s >"$d/since"
	done <<-END
		boot-ok|active|enabled|Mark the running system as good
		chargerd|active|enabled|LinHT battery charger
		doom|inactive|static|Doom
		fart|inactive|static|FART station
		fart-ui|inactive|static|FART screen
		first-boot|inactive|disabled|LinHT first boot
		gnssd|failed|enabled|LinHT GNSS receiver
		menu|active|enabled|LinHT main menu
		usb-gadget|active|enabled|LinHT USB network
		volume-ctrl|active|enabled|LinHT volume control
		web|active|enabled|LinHT web interface
		zmq-proxy|active|enabled|LinHT sample proxy
	END
	cp internal/settings/testdata/settings.yaml "$LINHT_FAKE/settings.yaml"
fi
bin="${LINHT_WEB:-}"
if [ -z "$bin" ]; then
	bin="$LINHT_FAKE/linht-web"
	CGO_ENABLED=0 go build -o "$bin" .
	set -- "${1:-8080}" -dev web
else
	set -- "${1:-8080}"
fi
port=$1
shift
exec "$bin" -listen "127.0.0.1:$port" -fake-radio -settings "$LINHT_FAKE/settings.yaml" \
	-update-dir "$LINHT_FAKE/update" -run-dir "$LINHT_FAKE" -data-dir "$LINHT_FAKE/data" -password-file "$LINHT_FAKE/data/web-password" -log-file "$LINHT_FAKE/data/log.db" -shell "$(command -v bash)" "$@"
