# v0.19.0 (Unreleased) 迁移指南

本文适用于从 v0.18.1 升级。当前发布依赖仍为 v0.18.1。仓库内示例通过本地替换验证待发布实现，独立生成的项目默认引用 v0.18.1。

## 1. Redis 幂等与 HTTP 409

- 将 `idempotence.NewRedisStore`、`idempotence.RedisStoreOptions`、`idempotence.RedisClient` 和 `idempotence.RedisStore` 分别替换为 `redisstore.New`、`redisstore.Options`、`redisstore.Client` 和 `redisstore.Store`。新子包路径为 `github.com/FlyTOmeLight/server-go/idempotence/redisstore`。路由仍接受 `idempotence.Store`，先执行鉴权与本次授权，再用 `middleware.IdempotentWithStore` 包装最终 handler。Redis 客户端由应用管理。保留原 `Prefix` 可延续已有键空间，`LockTTL` 需覆盖业务执行及结果写回。
- 本地与 Redis 实现默认捕获至多 1 MiB。成功响应超过上限时，首个请求仍收到原响应，框架保留终态以避免重复执行。同参数请求再次提交时返回 `409 IdempotentResponseNotReplayable`，执行结果未知时返回 `409 IdempotentOutcomeUnknown`。客户端应查询业务状态。直接换 token 重试可能重复执行。
- 同一身份与操作复用 token 并更换参数时，`ErrorIdempotentParameterMismatch` 从 HTTP 403 改为 409，错误标识 `IdempotentParameterMismatch` 保持不变。更新 SDK 错误分支、接口测试和网关状态码映射。

## 2. 代理授权与 Bearer 身份

- 将 `auth.Impersonate` 回调更新为 `func(c *core.Context, tenantID, userID, projectID string) error`，按目标租户、用户和项目共同授权。空项目 ID 也需按权限规则处理。代理成功时，未传目标项目头会清空 `KeyProjectID`，原项目仍可从 `KeyImpersonateOriginProjectID` 获取。只发送目标项目头会被拒绝。请求没有任何代理头时沿用已认证身份。
- `auth.BearerTokens` 要求唯一的 `Authorization` 值，多值返回 401。认证成功后，仅发布凭据关联的用户和 Bearer 模式，同时清空旧租户、项目、姓名、角色与代理来源。需要转发已验证用户身份时，在 Bearer 鉴权之后显式安装 `auth.InternalPropagatedIdentity`。

## 3. HTTP 诊断、Console、限流与 multipart

- `release` 模式使用 `httpintegration` 时，只有配置 `HTTPServer.AdminListen` 才能开启 `PprofEnable`，否则路由装配失败。配置独立管理地址，或关闭 pprof。示例的 Swagger 实例通过 `HTTPServer.SwaggerDocPrefix` 选择，值应与 `swagger.Register` 的实例名一致。Swagger 生成需扫描框架的 `errors` 和 `apierr`，以解析错误类型别名。
- Console 把请求改写到同一 Gin 引擎的 `/internal` 路由，在进程内执行目标路由的中间件和 handler。普通响应与 gzip 解压分别受 8 MiB 上限约束，超限返回 502。SSE 和 WebSocket 继续流式传输，Console 这条路径不再经由主监听地址回连。
- `middleware.RateLimit` 达到 `MaxKeys` 时淘汰最近最少使用的 key，新 key 获得自己的令牌桶。评估高基数 key 的流量并按实际活跃数量设置 `MaxKeys`，因为被淘汰的 key 再次访问时会重新获得令牌桶。
- `binder.Bind(c, &req).All()` 默认限制整个 multipart 请求体为 32 MiB，超限返回 413。按路由覆盖时，在绑定前设置 `c.Request = binder.WithMultipartBodyLimit(c.Request, limit)`。让 binder 首次解析 multipart，避免提前消费来源或大小无法验证的请求体。标准 `HTTPHost` 已安装 `middleware.MultipartCleanup()`。自行装配 Gin 时在解析前安装它，处理中间件返回后会移除 multipart 临时文件。

## 4. 装配、关停、配置监听与定时任务

- `app.Options.CloseTimeout` 默认 5 秒，同时用于 HTTP 排空和清理。直接使用宿主时可通过 `host.NewHTTPHostWithOptions` 传入 `host.HTTPHostOptions{CloseTimeout: timeout}`。部署时按 `PreStopDelay`、HTTP 排空及服务和模块的清理预算核对 Pod 终止期限。
- 在 `build` 回调内同步调用 `Runtime.Initialize` 和 `Runtime.AddService`。回调返回后 Runtime 冻结，后续注册会报错。多个模块初始化失败时，Bootstrap 按逆序分配剩余回滚预算，给后续模块保留清理时间。模块的 `Close(ctx)` 应响应截止时间。
- `conf.Manager` 分开管理订阅列表和重载锁。回调中新增和取消订阅可在下一次更新生效。把可能失败的校验放在准备阶段。提交回调在发布快照后执行，panic 会汇总为错误，其余提交仍会继续。`Watch` 会捕获重载 panic 并报告给 `onError`，后续文件变化仍可触发重载。
- `cron.TaskManager` 防止重复调度同一任务，并恢复同步回调和 worker 的 panic。使用 `SetErrorHandler` 接收错误。任务继续通过 `Start(ctx)` / `Stop(ctx)` 处理取消和退出。

## 5. 日志关闭接口

`(*logger.Logger).Close() error` 现在满足 `io.Closer`，返回合并后的同步与文件关闭错误。重复关闭返回第一次的结果。关闭后写入不会重新打开轮转文件，派生子 logger 也共享输出端的关闭状态。

直接调用 `log.Close()` 或 `defer log.Close()` 仍可编译，此时返回值会被丢弃。将 `log.Close` 作为 `func()` 回调使用时，用闭包适配。

```go
t.Cleanup(func() {
    if err := log.Close(); err != nil {
        t.Error(err)
    }
})
```

## 6. Go SDK、内部调用与 CLI

- `sdk.Client` 将 Resty 客户端改为私有字段。通过 `R()` 设置本次请求选项，通过 `Close()` 关闭自有连接。保留 `Clone()` 的调用方应在借用者结束后关闭原客户端。把原来直接调用 Resty 客户端的配置迁到 `sdk.Config` 或单次请求。
- `sdk.Config.Timeout` 以秒为单位，零值使用 30 秒。`NoTimeout: true` 可关闭 SDK 超时，调用方的 context 截止时间仍有效。长连接或流式调用需明确请求生命周期。`PagingRequest.Offset()` 在超过 `int` 上限时返回 `math.MaxInt`，分页查询仍应限制可接受的页码和页大小。
- 已移除 `sdk.AuthTypeAKSK`、`AccessKeyId`、`SecretAccessKey`、`internalsdk.NewInternalClient(ak, sk, endpoint)` 和内部客户端的 `EnableSTS`、`STSDuration`、`STSACL`、`EnableIdempotence`。改用 `sdk.AuthTypeAPIKey` 配置 API Key，或使用服务接受的认证方式。内部调用使用 `internalsdk.NewInternalClientWithConfig` 和 `internalsdk.Wrap`。需要幂等时按 API 契约在单次请求传入幂等键。
- `cli.Client` 和内置命令在缺少客户端时返回错误。复用同一个 `CommandLine` 执行命令时，框架在执行结束后重置相应内置 flag，例如 `apply` 的 `--filename` / `--directory` 和 `version` 的 `--output`。每次调用按需要传入参数，业务自定义 flag 仍由业务负责。

## 7. MongoDB 驱动 v2、时间编码与事务

- 将驱动 import 改为 `go.mongodb.org/mongo-driver/v2/...`。`(*mongodb.DB).GetFindOptions` 返回 `*options.FindOptionsBuilder`，可传给 v2 的 `Find`。`(*mongodb.DB).Transaction` 的回调接收 `context.Context`，用这个 context 执行集合操作。框架在独立的 5 秒清理上下文中关闭 session，即使事务 context 已取消也会尝试关闭。注：根 `go.mod` 已移除直接 v1 依赖，但若下游业务同时经 `pubsub` 引入 `dapr/go-sdk`，下游模块图中仍可能出现 Dapr 传递声明的 v1 依赖（Go 仅对主模块应用 `exclude`）。
- `mongodb.Time.MarshalBSONValue` 使用值接收者，非零时间写为 BSON int64 Unix 纳秒，零值写为 BSON Null。读取 int64 纳秒和 BSON DateTime 毫秒时返回 UTC 时间，Null 以及 v1 时代非指针字段遗留的空文档 `{}` 均会清零为零值 `Time{}`。升级查询和聚合前验证已有字段的 BSON 类型。仍含 DateTime 的字段可读，时间比较和索引查询需按存量编码验证。

## 8. SQL 初始化、连接配置与迁移

- MySQL 和 ClickHouse 初始化与版本探测均使用传入的 `ctx` 并透传 `ServerVersion`（保留上游驱动的版本兼容分支）；MySQL 默认保留 `Loc=time.Local` 以兼容存量 `DATETIME`，如需 UTC 可通过 `TimeZone` 或 `DSNParams`（如 `DSNParams = "loc=UTC"`）显式配置。使用 `db.NewDB` 或 `db.Module` 时为初始化分配明确的预算。
- SQLite 内存库（含 `file::memory:?cache=shared` 等共享内存 DSN）在未设 `MaxOpenConns` 时默认用单连接且不注入 WAL。可写文件库默认启用 WAL 与 `_busy_timeout=5000` 毫秒，显式 DSN 参数优先（不再强制默认 `_txlock=immediate`，避免并发只读事务争抢写锁，需要时可在 DSN 中显式指定）。部署文件库时确认数据库目录允许创建 WAL 所需的文件。
- GaussDB 通过 SQLSTATE 映射约束错误。`AIBaseDialector` 转发 GORM 方言的 `Apply` 和 `Translate`，已有方言配置与错误翻译可继续生效。`db.UTCTime.Value()` 交给 SQL 驱动的时间已转为 UTC。
- PostgreSQL、Kingbase 和 GaussDB 的拆分连接配置支持 `SSLMode` 和 `TimeZone`，默认值分别为 `disable` 和 `Asia/Shanghai`。数据库允许免密连接时可省略 `Password`。PostgreSQL 提供完整 `DSN` 时，以 DSN 为准。
- MySQL 迁移按会话 SQL 模式拆分多语句脚本，无需在 DSN 中开启 `multiStatements`；包含 `BEGIN...END`、`IF`、`CASE`、`LOOP`、`WHILE`、`REPEAT` 等复合语句体的存储过程/触发器/函数迁移脚本必须显式声明自定义 `DELIMITER`（单语句例程内的标量 `RETURN IF(...)` / `CASE` 表达式保持兼容）。MySQL DDL 有隐式提交，脚本应考虑中途失败后的恢复。新建 MySQL 历史表用 `DATETIME(6)`。在空库上调用 `Status(ctx)` 只查询并列出待应用迁移，历史表由 `Up` 等写操作创建。

## 9. Redis、Modbus 和通用数据结构

- Redis 的普通和懒加载构造都校验 `Addrs` 至少包含一个地址且每项非空，并在复制后的驱动配置中启用 `ContextTimeoutEnabled`。给 Redis 操作传入业务 context。懒加载模式允许 Redis 晚于应用上线。
- Modbus TCP 默认每实例 128 条连接，单次读写各 30 秒，可通过 `NewDefaultModbusServiceWithOptions` 的 `ServiceOptions` 调整。MBAP 长度只接受 2 到 254 字节，协议 ID 必须是 0。不同连接可并发调用 `API.GetRegister`，该实现需保护自己的共享数据并响应 context 取消。
- `datatypes.CaseInsensitiveMap` 优先匹配原键、再匹配小写键、最后按字典序选中其他同名键，删除时清除所有大小写变体。`compare.Less` 把可解析的数字字符串按数值排在普通字符串之前，`IsIncreasing` 校验严格递增。`cache.Cache` 默认最多 1024 条，超限淘汰最早插入的项，同键并发加载共享结果。需要更多容量时，在开始使用前设置 `MaxEntries`。

## 10. 已移除的包、路径助手和驱动代码

- 已移除 `pkg/safety`。配置密文用 `conf.EncryptSecret` 生成 AES-GCM 格式。需要继续读取旧 CBC 格式的业务，在自己的兼容层解密并重新加密。命令调用用固定可执行文件和校验过的独立参数替代 `ValidateCommand`。
- 已移除 `pkg/utils` 的 `JoinInt`。需要拼接数字再转成整数时，用 `strconv` 保留并处理溢出错误。若结果是标识符，可直接保留字符串。
- 已移除 `pkg/path.go` 中的 `GetWorkingDir`、`GetExecPath`、`GetExecDir`。改用 `os.Getwd`、`os.Executable` 及 `filepath.Dir`，并处理获取路径时的错误。
- 已清理达梦（Dameng）残留分支。依赖达梦的项目需要自行集成驱动。

## 示例与验证

四个独立示例已整理模块依赖。根模块与示例都运行 `go mod tidy -diff`。生成器让 Swagger 文件名、注册实例和项目配置保持一致，生成项目可直接运行 `make doc` 重新生成文档。`make check` 还会检查格式、执行单元测试与竞态检查、启动 PostgreSQL 和 MySQL 测试库，并运行示例与单模块、多模块生成项目的冒烟验证，包含读取生成的 Swagger 文档。
