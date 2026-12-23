# Luna 核心与官方组件

## 应用装配

从 examples/hello/main.go 开始阅读。示例显式加载可选的 .env 后调用 luna.Main(options())。Configure 直接更新默认配置，类型格式错误会在 New 阶段触发 panic。

全局中间件通过 Options.Middleware 接收 *rest.Chain，使用 Append 和 Prepend 组合。可信代理单独通过 Options.Proxies 配置。Configure 接收 *luna.Config，服务构造器通过 Runtime.Config() 读取最终配置，详见[配置说明](config.md)。

对于无外部资源的依赖，在 Routes 回调内构造并传入 routes.Register。回调每次 New 执行一次，复用 Options 时应用之间不会共享用户数据。Handler 直接捕获依赖，框架不需要为此安装请求 Scope。

对于需要延迟启动的服务，Options.Services 接受 luna.Services 构造的服务图。路由编译成功后才构建，第一次 ServeHTTP 也会触发准备。返回非空服务图后通过 luna.ServicesOf[T] 读取。服务构造器获得资源后立即调用 Runtime.OnShutdown 注册清理函数。构造失败会逆序执行已注册的清理函数。直接托管 App 的宿主负责关闭它。

## 配置归属

| 所有者 | 职责 |
| --- | --- |
| luna | 应用元数据、监听与关闭策略、应用日志选择 |
| rest.Config | 超时、请求限制、请求解析 |
| config/env | 显式加载文件、读取进程环境并转换类型 |
| 业务应用 | 把环境值传给实际使用的组件，决定启用哪些能力 |

新组件在自己的包里定义配置和默认值。应用在构建服务前用 env.Require 或 env.Value 检查必要配置。需要汇总错误时，应用可使用 errors.Join。

## 依赖约定

- 根包装配 rest、log，并读取官方 middleware 提供的请求 ID。应用按需导入 config/env。业务组件不通过导入根包获取应用实例。
- rest 保留基础 validation 依赖，提供 Req.Validate 和默认 422 响应。具体规则由应用导入 validation/rule。middleware 依赖 rest，提供可选的 RequestID 与 AccessLog，不反向进入 rest 核心。
- config/env 只依赖标准库。validation 可独立使用。log 仅通过 slog 组合，不依赖其他 Luna 包。
- 新组件优先使用标准库接口。引入需要独立版本管理的第三方驱动时，单独评估模块边界。
- 在根目录运行 go test . -run TestComponentBoundaries 检查生产依赖。修改允许列表时需要说明新增依赖的使用场景。

Controller 仍处于[设计阶段](controller.md)。

## 请求内共享数据

中间件用 `c.Set("user", user)` 写入，后续处理器用 `user, ok := c.Get("user").(*User)` 读取。键为字符串。跨包共享时建议用带前缀的常量，例如 `const UserKey = "auth.user"`，减少命名冲突。缺失和显式存入 nil 都返回 nil。

这些值只在当前 HTTP 处理链内有效，不会写入 `c.Req.Context()`。不要并发读写或在请求结束后保留 Context。首次写入才创建 Map，请求结束时清空并随 Context 复用。
