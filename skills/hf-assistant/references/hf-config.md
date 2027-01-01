# 追踪配置的有效来源

为何设置 .env 后配置不生效？远端配置中心选 [hf-config-center](hf-config-center.md)。

Trace dotenv and HF_CFG__ overrides or debug typed options.

## 实施步骤

1. 默认不读取 `.env`，先检查启动者实际传入的变量名。应用仅一处 `//hyperf:config profile` 启用文件层。依次查提供器默认值、`app.json`、已装配组件文件、`HF_ENV` 对应 JSON（默认 local）、`HF_CFG__` 标量覆盖、挂载密钥、专用运行变量与监听参数。
2. 对照 `HF_CONFIG_DIR` 及 `hf explain 'options components.mailer'`。多个提供器在相同路径提供标量会合成列表。`//hyperf:options` 的导出字段需唯一 config 标签，未知键与 null 均会失败。密钥挂载仅用空字符串占位，排查只报来源和类型。
3. 受管 HTTP 服务在 Boot 后读取 `http.read_timeout`、`http.write_timeout`、`http.idle_timeout`，默认各为 30s、60s、90s。用时长字符串，设为 `"0s"` 关闭单项。要用 `HF_CFG__HTTP__READ_TIMEOUT`，先在配置树定义字符串键。
4. 动态策略由应用独占一个业务根。用 `config.CheckMounts` 核对挂载冲突，`config.ParseProfile` 只接收 1 MiB 以内、键为小写蛇形的 JSON 对象。先校验候选，再一次 `repo.Set("policy", values)`。省略的旧字段随整棵替换消失，显式 null 用 `Has` 区分。已注入的选项不会自动重建。

从父目录运行 `hf doctor --json APP` 时，`HF_CONFIG_DIR` 相对于项目根，按 `profile_source` 检查来源。直接启动应用时请核对进程工作目录。`HF_SECRETS_DIR` 须用绝对路径。不要把这些目录的运行时文件放进构建资源。

## 核验

在目标版本运行 `go doc github.com/hyperf/hf/config.LoadRuntime`，对照内核专用环境变量，另查应用是否启用 profile。

## 场景一 · 验证覆盖次序

- 前置 启用 profile 的 minimal 副本，配置含 http.addr。
- 操作 只把 `HF_HTTP_ADDR=127.0.0.1:18001` 写入临时 .env，启动查看地址。再直接将该变量传给 `hf serve`。
- 预期 第一次仍用配置地址，第二次用 18001。若不同，定位提前加载环境的包装器。
- 失败与清理 停服务，移除临时文件和变量，不打印环境。

## 场景二 · 类型拒绝

- 前置 已声明正整数 components.mailer.limit 的强类型选项。
- 操作 用 `HF_CFG__COMPONENTS__MAILER__LIMIT=bad` 和空串分别构建应用，再在选项 JSON 中添加未知键。
- 预期 无效整数或未声明的选项字段导致失败，诊断不含测试敏感串。未声明的 HF_CFG__ 路径不应创建新字段，需另测。
- 失败与清理 对照 `hf doctor --json` 与实际启动，恢复配置后复测。

## PHP 对照边界

- 部分迁移 · `hyperf/config`、`hyperf/helper`

主线手册 · [配置](https://github.com/hyperf/hf-docs/blob/main/core/config.md)
