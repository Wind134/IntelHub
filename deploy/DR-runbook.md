# IntelHub 主备切换与巡检说明（主节点 = primary-node，冷备 = standby-vps）

## 当前拓扑

| 角色 | 节点 | 组件 | 状态 |
|---|---|---|---|
| 主 | `primary-node` | `intel-hub` (`systemd --user`) -> `127.0.0.1:8787` / `8788` | 运行中 |
| 主 | `primary-node` | `cloudflared` (`systemd --user`) -> `intel.example.com` / `board.example.com` | 运行中 |
| 备 | `standby-vps` | `intel-hub` (`systemd --user`) | 已停 + 已禁用（冷备） |
| 备 | `standby-vps` | `cloudflared` + 哨兵巡检（`sentinel-check.sh` + `sentinel-mailer.py`） | 按需启用 |

数据流：主节点 SQLite（`~/.hermes/intel/intel_hub.db`）-> 每日 `03:35` / `13:35` + `@reboot sleep 300` -> `backup-to-standby.sh` -> 冷备节点 `~/backups/intel-hub/`（保留 14 天）。

---

## 切换至冷备节点（主节点不可用时）

1. 在 `standby-vps` 上恢复最新备份快照并启动服务：
   ```bash
   cd ~/backups/intel-hub && ls -t | head -1
   systemctl --user stop intel-hub
   rm -f ~/.hermes/intel/intel_hub.db{,-wal,-shm}
   cp intel_hub_<最新>.db ~/.hermes/intel/intel_hub.db
   chmod 600 ~/.hermes/intel/intel_hub.db
   systemctl --user enable --now intel-hub
   ```
2. 在 DNS 控制台将两条公网域名的 CNAME 目标改指冷备节点隧道 `<STANDBY_TUNNEL_ID>.cfargotunnel.com`（隧道 `standby-tunnel`）：
   - `board.example.com`（资金看板 `8788`）
   - `intel.example.com`（情报 API `8787`）
3. 验证冷备服务可达：
   ```bash
   curl -s -o /dev/null -w '%{http_code}\n' https://board.example.com/
   curl -s https://intel.example.com/api/v1/health
   ```

---

## 切回主节点

1. 确认主节点服务运行正常：`systemctl --user status intel-hub cloudflared`
2. 如冷备接管期间产生了新数据，先从 `standby-vps` 热备一份带回主节点：
   ```bash
   ssh standby-vps '~/.local/bin/intel-hub backup --config ~/.hermes/intel/config.yaml --out /tmp/intel_failback.db'
   scp standby-vps:/tmp/intel_failback.db ~/.hermes/intel/intel_hub.db
   systemctl --user restart intel-hub
   ```
3. 将 DNS 两条记录的 CNAME 改回主节点隧道 `<PRIMARY_TUNNEL_ID>.cfargotunnel.com`（隧道 `primary-tunnel`），并在冷备节点停用 `intel-hub`（`systemctl --user disable --now intel-hub`）。
4. 修改 `cloudflared` 配置后务必执行 `systemctl --user restart cloudflared`，并检查没有多余手动进程残留（`pgrep -af cloudflared`）。

---

## 注意事项

- **严禁主备同时运行 `intel-hub`**：会导致双份上游采集、双份大模型消耗以及重复推送。
- 若主节点为桌面/物理机常驻部署，需启用用户级 linger（`sudo loginctl enable-linger $USER`）并关闭自动休眠：
  `sudo systemctl mask sleep.target suspend.target hibernate.target hybrid-sleep.target`
- 哨兵巡检（`deploy/sentinel-check.sh` 与 `deploy/sentinel-mailer.py`）所有真实地址、Webhook 与 SMTP 凭据均放在本机 `~/.config/intel-sentinel/*.env` 中，勿写入仓库脚本。
