#!/usr/bin/env bash
set -euo pipefail

# Optional local override file (~/.config/intel-sentinel/backup.env):
#   BACKUP_REMOTE_TARGET="standby-vps"   # SSH host alias or user@backup-host
#   BACKUP_REMOTE_DIR="~/backups/intel-hub"
#   BACKUP_REMOTE_PORT="22"              # Optional (omit to use ~/.ssh/config)
#   BACKUP_SSH_KEY="$HOME/.ssh/id_intel_backup" # Optional
#   BACKUP_CONFIG_PATH="$HOME/.hermes/intel/config.yaml"
[ -f "$HOME/.config/intel-sentinel/backup.env" ] && source "$HOME/.config/intel-sentinel/backup.env"

BACKUP_DIR="${BACKUP_DIR:-$HOME/.hermes/intel/backups}"
REMOTE_TARGET="${BACKUP_REMOTE_TARGET:?Set BACKUP_REMOTE_TARGET in ~/.config/intel-sentinel/backup.env}"
REMOTE_DIR="${BACKUP_REMOTE_DIR:-~/backups/intel-hub}"
REMOTE_PORT="${BACKUP_REMOTE_PORT:-}"
SSH_KEY="${BACKUP_SSH_KEY:-}"
CONFIG_PATH="${BACKUP_CONFIG_PATH:-$HOME/.hermes/intel/config.yaml}"
LOG_FILE="${BACKUP_LOG_FILE:-$HOME/.hermes/intel/backup.log}"

SSH_OPTS=(-o BatchMode=yes)
if [ -n "$SSH_KEY" ]; then
  SSH_OPTS+=(-i "$SSH_KEY")
fi
if [ -n "$REMOTE_PORT" ]; then
  SSH_OPTS+=(-p "$REMOTE_PORT")
fi

mkdir -p "$BACKUP_DIR" "$(dirname "$LOG_FILE")"
STAMP=$(TZ=Asia/Shanghai date "+%Y%m%d_%H%M%S")
SNAP="$BACKUP_DIR/intel_hub_${STAMP}.db"

# Create consistent hot snapshot via SQLite VACUUM INTO
"$HOME/.local/bin/intel-hub" backup --config "$CONFIG_PATH" --out "$SNAP" >/dev/null
chmod 600 "$SNAP"

# Sync snapshot to standby node (safely quote REMOTE_DIR while preserving leading ~/ expansion)
if [[ "$REMOTE_DIR" == "~/"* ]]; then
  sub="${REMOTE_DIR#~/}"
  REMOTE_DIR_Q="\$HOME/'${sub//\'/\'\\\'\'}'"
elif [[ "$REMOTE_DIR" == "~" ]]; then
  REMOTE_DIR_Q="\$HOME"
else
  REMOTE_DIR_Q="'${REMOTE_DIR//\'/\'\\\'\'}'"
fi
SNAP_BASE="$(basename "$SNAP")"
SNAP_BASE_Q="'${SNAP_BASE//\'/\'\\\'\'}'"
ssh "${SSH_OPTS[@]}" "$REMOTE_TARGET" "mkdir -p ${REMOTE_DIR_Q} && chmod 700 ${REMOTE_DIR_Q}"
ssh "${SSH_OPTS[@]}" "$REMOTE_TARGET" "umask 077 && cat > ${REMOTE_DIR_Q}/${SNAP_BASE_Q}" < "$SNAP"

# Keep last 3 days locally, last 14 days on standby node
find "$BACKUP_DIR" -name 'intel_hub_*.db' -mtime +3 -delete
ssh "${SSH_OPTS[@]}" "$REMOTE_TARGET" "find ${REMOTE_DIR_Q} -name 'intel_hub_*.db' -mtime +14 -delete"

TS=$(TZ=Asia/Shanghai date "+%Y-%m-%d %H:%M:%S")
echo "[$TS] BACKUP_OK $(basename "$SNAP") $(du -h "$SNAP" | cut -f1)" >> "$LOG_FILE"
