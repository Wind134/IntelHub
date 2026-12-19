# deploy/edge-collector

国内节点（CN-Edge）A 股分钟线边缘采集与离线断点续传服务（纯 Python 3 标准库实现，零第三方依赖即可运行）：

- **主备路由**：配置 `TUSHARE_TOKEN` 时自动使用 **Tushare Pro `rt_min` 主源 + 腾讯财经 `mkline` 备源**；未配置时自动使用 **腾讯财经主源 + AKShare 备源**。
- **增量去重与交易时段节能**：启动首轮强制预热最新交易日 K 线，后续仅在 A 股交易时段（北京时间工作日 09:25–11:35 / 12:55–15:05）拉取并按 `(symbol, close_time_ms)` 增量入队，休市时段仅负责回填本地离线缓存。
- **离线环形缓存 (`DiskRingSpool`)**：跨海网络抖动或主节点重启时自动落盘 SQLite，恢复后按时间顺序批量回填至 `POST /api/v1/market/bars`。
- **严格原始未复权 (`adjusted=False`)**：确保 Go `BarStore` 与 `quant-lab` 永远不混入前复权数据。

## 国内备机（`machine_internal`）部署步骤

```bash
mkdir -p ~/.hermes/intel ~/.config/systemd/user
cp deploy/edge-collector/edge-collector.env.example ~/.hermes/intel/edge-collector.env
# 编辑 ~/.hermes/intel/edge-collector.env 填写 INTEL_HUB_API_TOKEN 与 TUSHARE_TOKEN

cp deploy/edge-collector/edge-collector.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now edge-collector.service
systemctl --user status edge-collector.service
journalctl --user -u edge-collector.service -f
```
