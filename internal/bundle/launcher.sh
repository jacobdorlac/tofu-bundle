#!/bin/sh

set -eu

bundle_dir=$(CDPATH= cd -P -- "$(dirname -- "$0")/.." && pwd -P)
if [ "${TF_CLI_CONFIG_FILE+x}" = x ]; then
    exec "$bundle_dir/libexec/tofu" "$@"
fi

TF_CLI_CONFIG_FILE=$(mktemp "${TMPDIR:-/tmp}/tofu-bundle.XXXXXXXX")
export TF_CLI_CONFIG_FILE
trap 'rm -f -- "$TF_CLI_CONFIG_FILE"' 0

TOFU_BUNDLE_MIRROR="$bundle_dir/providers" awk '
    BEGIN {
        path = ENVIRON["TOFU_BUNDLE_MIRROR"]
        print "provider_installation {"
        print "  filesystem_mirror {"
        printf "    path = \""
        for (i = 1; i <= length(path); i++) {
            c = substr(path, i, 1)
            if (c == "\\" || c == "\"") printf "\\"
            if (c == "\n") printf "\\n"
            else if (c == "\r") printf "\\r"
            else if (c == "\t") printf "\\t"
            else printf "%s", c
        }
        print "\""
        print "  }"
        print "}"
    }
' > "$TF_CLI_CONFIG_FILE"

"$bundle_dir/libexec/tofu" "$@"
