# deploy/broker-qmt

东方财富迅投 `miniQMT`（`xtquant`）合规 A 股执行侧车，**默认处于关闭状态（`QMT_ENABLED=false`、`QMT_TRD_ENV=SIMULATE`）**，所有真实账号与密码均通过环境变量注入，绝不入库或提交到 Git。

启用前提：
1. 在东方财富开通合法 QMT / miniQMT 量化权限，并在本地 Windows / 国内节点登录 miniQMT 客户端；
2. 配置环境变量：`QMT_ENABLED=true`、`QMT_USERDATA_PATH=...`、`QMT_ACCOUNT_ID=...`、`BROKER_QMT_TOKEN=<random_secret>`；
3. 主控服务端设置 `BROKER_QMT_ENABLED=true` 与 `BROKER_QMT_URL=http://127.0.0.1:18821`。
