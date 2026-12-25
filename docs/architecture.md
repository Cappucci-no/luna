# Luna 核心与官方组件

## 应用装配

从 examples/hello/main.go 开始阅读。示例显式加载可选的 .env 后调用 luna.Main(options())。Configure 直接更新默认配置，类型格式错误会在 New 阶段触发 panic。

示例通过 `rest.New(rest.Options{...})` 一次装配独立 REST `Engine`：`Options.Middleware` 按切片顺序提供全局中间件，`Options` 还接收可信代理。`Engine` 统一负责 HTTP 执行，`Router` 负责路由声明与编译，没有额外的内核层。文件系统不进入构造函数：`c.File` 和 `c.Download` 在调用点接收显式的 `fs.FS`。错误映射与 panic 恢复由 `middleware.Errors`、`middleware.Recovery` 按需组合，`Engine` 没有隐式日志或错误策略。构造后只保留路由声明，不再向引擎追加全局中间件。`luna.Options.Configure` 接收 `*luna.Config`，只管理应用、服务器和日志；服务构造器通过 `Runtime.Config()` 读取最终应用配置，详见[配置说明](config.md)。

对于无外部资源的依赖，在构建 REST `Engine` 时构造并传给 routes.Register。Handler 直接捕获依赖，框架不需要为此安装请求 Scope。预构建的 `*rest.Engine` 是显式共享对象；需要独立路由和状态的应用应分别构建引擎。`luna.Options.Rest` 接收这个引擎，不再第二次解释其配置。

对于需要延迟启动的服务，`luna.Options.Services` 接受 `luna.Services` 构造的服务图。Run、Serve 或第一次直接 ServeHTTP 在构建服务前完成应用启动检查并编译路由；成功后路由表冻结，后续请求复用编译结果。独立 `Engine` 则在第一次请求时编译路由，失败时返回 503，不进入中间件或 Handler。返回非空服务图后，App 在请求边界把它放入上下文，通过 `luna.ServicesOf[T]` 读取。服务构造器获得资源后立即调用 Runtime.OnShutdown 注册清理函数。构造失败会逆序执行已注册的清理函数。直接托管 App 的宿主负责关闭它。

## 配置归属

| 所有者 | 职责 |
| --- | --- |
| luna | 应用元数据、监听与关闭策略、应用日志选择 |
| rest.Engine | 全局中间件与可信代理 |
| fs.FS | `File` / `Download` 在调用点指定的文件集合 |
| rest/middleware | 请求 ID、访问日志、错误策略、panic 恢复、请求限制与超时 |
| rest.FormOptions / rest.DecodeOptions | 单次表单或 JSON 解析选项 |
| config/env | 显式加载文件、读取进程环境并转换类型 |
| 业务应用 | 把环境值传给实际使用的组件，决定启用哪些能力 |

新组件在自己的包里定义配置和默认值。应用在构建服务前用 env.Require 或 env.Value 检查必要配置。需要汇总错误时，应用可使用 errors.Join。

## 依赖约定

- 根包装配 rest、log，并读取官方 middleware 提供的请求 ID。应用按需导入 config/env。业务组件不通过导入根包获取应用实例。
- rest 保留基础 validation 依赖，提供 FormValue/FormOptions 和默认 422 响应。具体规则由应用导入 validation/rule。middleware 依赖 rest，提供可选的 RequestID、Logger、Recovery、Errors、BodyLimit 和协作式 Timeout，不反向进入 rest 核心。
- config/env 只依赖标准库。validation 可独立使用。log 仅通过 slog 组合，不依赖其他 Luna 包。
- 新组件优先使用标准库接口。引入需要独立版本管理的第三方驱动时，单独评估模块边界。
- 在根目录运行 go test . -run TestComponentBoundaries 检查生产依赖。修改允许列表时需要说明新增依赖的使用场景。

## 源码布局

根包只保留完整应用的装配与生命周期：`luna.go` 定义 `App`，`config.go` 定义应用配置和日志构造，`server.go` 负责监听、服务、优雅关闭和连接数限制，`services.go` 定义服务构造契约、注入和读取。

`rest` 按请求生命周期分层，每个文件只有一个主题：

| 文件 | 职责 |
| --- | --- |
| `engine.go` | `Options`、`New`、`Engine` 的生命周期、请求上下文池与响应提交 |
| `router.go` | 路由声明、派生作用域和路由表 |
| `dispatcher.go` | 路由编译、`ServeMux` 适配与分发 |
| `handler.go` | `Handler`、`Middleware`、`Chain` 与标准 Handler 适配 |
| `context.go`、`request.go`、`response.go` | `Context` 接口、请求输入与响应状态机 |
| `error.go` | 错误类型、策略、渲染与状态解析 |
| `bind.go`、`form.go` | 数据与文件绑定、校验接入、表单解析与上传 |
| `proxy.go` | 可信代理与客户端地址解析 |

`rest/middleware` 只放独立可选的 `RequestID`、`Logger`、`Recovery`、`Errors`、`BodyLimit` 和 `Timeout`。`validation`、`config/env`、`log`、`openapi` 各自是独立包，不把其内部实现拆进根包或 `rest`。

文件数量不是目标。职责明确的 `response.go` 状态机和 `bind.go` 绑定实现可以保持单文件；只有出现独立主题或所有权边界时才新增文件。测试与对应职责同名，共用测试辅助保留在 `rest/rest_test.go`，跨组件装配和依赖边界放在根目录的 `architecture_test.go`。

Controller 仍处于[设计阶段](controller.md)。

## 请求内共享数据

中间件用 `c.Set("user", user)` 写入，后续处理器用 `user, ok := c.Get("user").(*User)` 读取。键为字符串。跨包共享时建议用带前缀的常量，例如 `const UserKey = "auth.user"`，减少命名冲突。缺失和显式存入 nil 都返回 nil。

这些值只在当前 HTTP 处理链内有效，不会写入 `c.Req.Context()`。不要并发读写或在请求结束后保留 Context。首次写入才创建 Map，请求结束时清空并随 Context 复用。
