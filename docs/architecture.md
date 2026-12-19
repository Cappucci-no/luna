# Luna 核心与官方组件

## 应用装配

从 examples/hello/main.go 开始阅读。luna.Main(options()) 负责进程入口。测试调用 luna.New(options())，复用同一套配置、错误映射和路由。

对于无外部资源的依赖，在 Routes 回调内构造并传入 routes.Register。回调每次 New 执行一次，复用 Options 时应用之间不会共享用户数据。Handler 直接捕获依赖，框架不需要为此安装请求 Scope。

对于需要延迟启动的服务，Options.Services 接受 luna.BuildServices 构造的服务图。路由编译成功后才构建，第一次 ServeHTTP 也会触发准备。返回非空服务图后通过 luna.ServicesOf[T] 读取。服务构造器获得资源后立即调用 Runtime.OnShutdown 注册清理函数。构造失败会逆序执行已注册的清理函数。直接托管 App 的宿主负责关闭它。

## 配置归属

| 所有者 | 职责 |
| --- | --- |
| luna | 应用元数据、监听与关闭策略、应用日志选择 |
| rest.Config | 超时、请求限制、请求 ID、访问日志 |
| config.Env | 读取环境、解析类型、汇总读取错误 |
| config/preset | 显式导入的现有预设，保留现有使用方和测试 |
| 业务应用 | 把环境值传给实际使用的组件，决定启用哪些能力 |

新组件在自己的包里定义配置和默认值。应用读取完环境后检查 env.Err()，再创建服务。已有 preset 配置等组件落地后逐项迁移，迁移前用现有测试核对默认值、覆盖顺序和解析错误。

## 依赖约定

- 根包装配 rest 和 log。业务组件不通过导入根包获取应用实例。
- rest 保留基础 validation 依赖，提供 Req.Validate 和默认 422 响应。具体规则由应用导入 validation/rule。
- config 与 validation 可独立使用。log 通过 slog 组合，和 rest 共享内部请求 ID 约定。
- 新组件优先使用标准库接口。引入需要独立版本管理的第三方驱动时，单独评估模块边界。
- 在根目录运行 go test . -run TestComponentBoundaries 检查生产依赖。修改允许列表时需要说明新增依赖的使用场景。

Controller 仍处于[设计阶段](controller.md)。
