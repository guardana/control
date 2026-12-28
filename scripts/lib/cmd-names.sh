#!/usr/bin/env bash
# renamed_cmd: the name a cmd directory takes when rename-product.sh renames
# the product. It lives apart from that script so a test can call it without
# running a rename.

# renamed_cmd <dir-name> <old-slug> <new-slug> <old-gateway> <new-gateway> <old-notifier> <new-notifier>
# Prints the directory's new name, or its name when no old value is in it.
# The name gets one substitution, from the name it has: a second one would read
# the first one's output. The gateway and the notifier are tried first, as in
# the content pass, because a one-segment slug is a prefix of both names.
renamed_cmd() {
  local name="$1"
  case "${name}" in
    *"$4"*) name="${name//$4/$5}" ;;
    *"$6"*) name="${name//$6/$7}" ;;
    *"$2"*) name="${name//$2/$3}" ;;
  esac
  printf '%s\n' "${name}"
}
