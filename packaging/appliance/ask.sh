#!/bin/sh
# FleetWarden appliance installer: asks the FleetWarden settings inside the
# Debian installer, in the installer's own interface and language. Runs as
# partman/early_command, so after the network and user questions and before
# the disks are touched; the answers are applied at the first boot of the
# installed system (fleetwarden-firstboot, fleetwarden-server setup).
#
# Any question can be answered in a preseed file instead (fleetwarden/...):
# a preseeded question is not asked. Questions have priority high, so an
# automated install (priority=critical) keeps the defaults.
#
# Runs in the installer's busybox shell: POSIX sh only.
set -e

ANSWERS=/tmp/fleetwarden-answers
TEMPLATES=/cdrom/fleetwarden/fleetwarden.templates

# Partitioning can be started again from the main menu; ask only once.
[ -e "$ANSWERS" ] && exit 0

debconf-loadtemplate fleetwarden "$TEMPLATES"
# shellcheck disable=SC1091
. /usr/share/debconf/confmodule
db_capb backup
db_settitle fleetwarden/title

# ---- validation (the server checks everything again at first boot) ----

chars() { printf %s "$1" | tr -d '\200-\277' | wc -c; }
matches() { printf %s "$1" | grep -Eq "$2"; }

valid_password() {
    n=$(chars "$1")
    [ "$n" -ge 12 ] && [ "$n" -le 256 ] && ! printf %s "$1" | grep -qi admin
}
valid_email() { [ -z "$1" ] || matches "$1" '^[^@[:space:]<>"(),;:]+@[A-Za-z0-9.-]+\.[A-Za-z0-9-]+$'; }
valid_url() { [ -z "$1" ] || matches "$1" '^https?://([A-Za-z0-9.-]+|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?/?$'; }
valid_host() { matches "$1" '^[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?$'; }
valid_port() { matches "$1" '^[0-9]{1,5}$' && [ "$1" -ge 1 ] && [ "$1" -le 65535 ]; }
valid_proxies() {
    [ -z "$1" ] && return 0
    ipv4='((25[0-5]|2[0-4][0-9]|1?[0-9]?[0-9])\.){3}(25[0-5]|2[0-4][0-9]|1?[0-9]?[0-9])(/(3[0-2]|[12]?[0-9]))?'
    ipv6='[0-9A-Fa-f]{0,4}(:[0-9A-Fa-f]{0,4}){2,7}(/(12[0-8]|1[01][0-9]|[1-9]?[0-9]))?'
    for p in $(printf %s "$1" | tr ',' ' '); do
        matches "$p" "^($ipv4|$ipv6)\$" || return 1
    done
    printf %s "$1" | grep -Eq '^[^,]+(,[^,]+)*$'
}

# Shows an error; the question it belongs to is asked again.
# The installer resets the title after a question; set ours every time.
title() { db_settitle fleetwarden/title || true; }

complain() {
    title
    db_fset "fleetwarden/err_$1" seen false
    db_input critical "fleetwarden/err_$1" || true
    db_go || true
}

# Asks one question (again). Returns 30 when the user pressed Go Back.
ask() {
    title
    db_fset "$1" seen false
    db_input high "$1" || true
    db_go
}

get() { db_get "$1"; printf %s "$RET"; }
# Answers that were preseeded are not asked; an invalid preseeded answer is.
preseeded() { db_fget "$1" seen; [ "$RET" = true ]; }
ask_unless_preseeded() {
    if preseeded "$1" && [ -z "${retry:-}" ]; then return 0; fi
    ask "$1"
}

# ---- the questions, as steps so Go Back works ----

step=1
retry=
while [ "$step" -gt 0 ] && [ "$step" -le 12 ]; do
    rc=0
    case $step in
    1)  if preseeded fleetwarden/admin_password && [ -z "$retry" ]; then
            :
        else
            db_set fleetwarden/admin_password ""
            db_set fleetwarden/admin_password_again ""
            db_fset fleetwarden/admin_password seen false
            db_fset fleetwarden/admin_password_again seen false
            title
            db_beginblock
            db_input high fleetwarden/admin_password || true
            db_input high fleetwarden/admin_password_again || true
            db_endblock
            db_go || rc=$?
        fi
        if [ $rc -eq 0 ]; then
            pw=$(get fleetwarden/admin_password)
            again=$(get fleetwarden/admin_password_again)
            if preseeded fleetwarden/admin_password && [ -z "$retry" ] && [ -z "$again" ]; then
                again=$pw # a preseed needs to give the password only once
            fi
            if [ -n "$pw" ] && ! valid_password "$pw"; then
                complain password_short; retry=1; continue
            fi
            if [ "$pw" != "$again" ]; then
                complain password_mismatch; retry=1; continue
            fi
        fi ;;
    2)  ask_unless_preseeded fleetwarden/admin_email || rc=$?
        if [ $rc -eq 0 ] && ! valid_email "$(get fleetwarden/admin_email)"; then
            complain email; retry=1; continue
        fi ;;
    3)  ask_unless_preseeded fleetwarden/access || rc=$? ;;
    4)  ask_unless_preseeded fleetwarden/trusted_proxies || rc=$?
        if [ $rc -eq 0 ] && ! valid_proxies "$(get fleetwarden/trusted_proxies | tr -d ' ')"; then
            complain proxies; retry=1; continue
        fi ;;
    5)  ask_unless_preseeded fleetwarden/public_url || rc=$?
        if [ $rc -eq 0 ] && ! valid_url "$(get fleetwarden/public_url)"; then
            complain url; retry=1; continue
        fi ;;
    6)  ask_unless_preseeded fleetwarden/channel || rc=$? ;;
    7)  ask_unless_preseeded fleetwarden/smtp || rc=$?
        if [ $rc -eq 0 ] && [ "$(get fleetwarden/smtp)" != true ]; then
            step=13; continue
        fi ;;
    8)  ask_unless_preseeded fleetwarden/smtp_host || rc=$?
        if [ $rc -eq 0 ] && ! valid_host "$(get fleetwarden/smtp_host)"; then
            complain host; retry=1; continue
        fi ;;
    9)  ask_unless_preseeded fleetwarden/smtp_security || rc=$?
        if [ $rc -eq 0 ] && ! preseeded fleetwarden/smtp_port; then
            # Suggest the usual port for the chosen security.
            case "$(get fleetwarden/smtp_security)" in
                tls) db_set fleetwarden/smtp_port 465 ;;
                none) db_set fleetwarden/smtp_port 25 ;;
                *) db_set fleetwarden/smtp_port 587 ;;
            esac
        fi ;;
    10) ask_unless_preseeded fleetwarden/smtp_port || rc=$?
        if [ $rc -eq 0 ] && ! valid_port "$(get fleetwarden/smtp_port)"; then
            complain port; retry=1; continue
        fi ;;
    11) ask_unless_preseeded fleetwarden/smtp_username || rc=$?
        if [ $rc -eq 0 ] && [ -n "$(get fleetwarden/smtp_username)" ]; then
            if [ "$(get fleetwarden/smtp_security)" = none ]; then
                complain no_tls; step=9; retry=1; continue
            fi
            ask_unless_preseeded fleetwarden/smtp_password || rc=$?
        fi ;;
    12) ask_unless_preseeded fleetwarden/smtp_from || rc=$?
        if [ $rc -eq 0 ] && { [ -z "$(get fleetwarden/smtp_from)" ] || ! valid_email "$(get fleetwarden/smtp_from)"; }; then
            complain from; retry=1; continue
        fi ;;
    esac
    retry=
    if [ $rc -eq 30 ]; then
        step=$((step - 1))
        [ $step -eq 0 ] && step=1
    else
        step=$((step + 1))
    fi
done

# ---- hand the answers to the installed system ----

lang=$(get debian-installer/language | cut -d: -f1 | cut -d_ -f1)
[ "$lang" = nl ] || lang=en
if [ "$(get fleetwarden/access)" = local ]; then listen=127.0.0.1:8080; else listen=0.0.0.0:8080; fi

umask 077
{
    echo "# FleetWarden appliance installer answers; removed at first boot."
    echo "FW_LISTEN=$listen"
    echo "FW_TRUSTED_PROXIES=$(get fleetwarden/trusted_proxies | tr -d ' ')"
    echo "FW_ADMIN_PASSWORD=$(get fleetwarden/admin_password)"
    echo "FW_ADMIN_EMAIL=$(get fleetwarden/admin_email)"
    echo "FW_LANGUAGE=$lang"
    echo "FW_PUBLIC_URL=$(get fleetwarden/public_url)"
    echo "FW_CHANNEL=$(get fleetwarden/channel)"
    if [ "$(get fleetwarden/smtp)" = true ]; then
        echo "FW_SMTP_HOST=$(get fleetwarden/smtp_host)"
        echo "FW_SMTP_PORT=$(get fleetwarden/smtp_port)"
        echo "FW_SMTP_SECURITY=$(get fleetwarden/smtp_security)"
        user=$(get fleetwarden/smtp_username)
        echo "FW_SMTP_USERNAME=$user"
        [ -n "$user" ] && echo "FW_SMTP_PASSWORD=$(get fleetwarden/smtp_password)"
        echo "FW_SMTP_FROM=$(get fleetwarden/smtp_from)"
    fi
} >"$ANSWERS.new"
mv "$ANSWERS.new" "$ANSWERS"

# The installer copies its answer database to /var/log/installer on the new
# system; keep the passwords out of it.
for q in admin_password admin_password_again smtp_password; do
    db_set "fleetwarden/$q" ""
done
db_settitle debian-installer/main-menu-title || true
exit 0
