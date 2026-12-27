#!/bin/sh
# Replaces linht-web on a radio: dev/deploy.sh <program> [address]
# The one that was there is kept as linht-web.old.
set -e
host="root@${2:-10.17.17.17}"
dir=/opt/linht-web
scp "$1" "$host:$dir/linht-web.new"
ssh "$host" "cd $dir && chmod 755 linht-web.new && { [ -e linht-web.old ] || cp linht-web linht-web.old; } && mv linht-web.new linht-web && systemctl restart linht-web"
echo "Open http://${2:-10.17.17.17}/"
