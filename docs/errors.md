# Luna 错误处理

Handler 返回普通 error。错误策略是可选中间件，不绑定引擎入口，也不参与核心调度。`middleware.Errors` 在构造时收集策略并返回普通 `rest.Middleware`：

```go
app := rest.New(rest.Options{Middleware: []rest.Middleware{
    middleware.Errors(func(e *rest.Errors) {
        e.Map(user.ErrNotFound, http.StatusNotFound)
        e.Map(user.ErrDuplicate, http.StatusConflict)
        e.Handler(func(c *rest.Context, err error) error {
            if errors.Is(err, user.ErrDuplicate) {
                return c.Status(http.StatusConflict).JSON(map[string]string{
                    "message": "邮箱已注册",
                })
            }

            return rest.DefaultErrorHandler(c, err)
        })
    }),
}})
```

`Map` 只声明错误到标准 4xx、5xx 状态的映射，`errors.Is` 匹配，注册顺序中第一个命中生效。`Handler` 为整个策略设置渲染器，接收错误链中的原始 error。渲染前策略已经设置好状态：`c.JSON(v)` 不写 `c.Status` 时保留该状态，显式状态可以覆盖。渲染器返回 nil 表示接受当前声明；没有声明响应时，提交已解析的状态和空正文。`Map` 的 nil 目标或非法状态、`Handler(nil)` 都在构造策略时 panic。

未写自定义渲染器，或渲染器调用 `DefaultErrorHandler` 时，使用内置安全 JSON。`http.StatusText` 决定消息，不输出 `err.Error()`。状态解析顺序为：`validation.Errors` 422，`context.DeadlineExceeded` 503，错误链中首个 `StatusCode() int` 给出的合法状态，请求超限 413 或读取超时 408，其他错误 500。验证失败额外携带字段错误。

渲染器返回 error 时，外层中间件可以继续观察或处理它；错误到达内核时使用固定 500 JSON。内核不恢复 panic。需要把 panic 转为响应时显式安装 `middleware.Recovery`，并放在 `middleware.Errors` 外层，覆盖业务 Handler 和自定义渲染器：

```go
app := rest.New(rest.Options{Middleware: []rest.Middleware{
    middleware.RequestID(),
    middleware.Logger(middleware.LoggerConfig{}),
    middleware.Recovery(middleware.RecoveryConfig{}),
    middleware.Errors(func(e *rest.Errors) {
        e.Map(user.ErrNotFound, http.StatusNotFound)
    }),
}})
```

`Recovery` 在响应未提交时与业务错误策略分开处理 panic：记录 `request panic`、panic 值和堆栈，然后写入固定 500 JSON 并返回 nil。响应已经提交时重新抛出 `http.ErrAbortHandler` 中止连接；该值原样传递且不记录。未安装 Recovery 时，panic 交给宿主服务器；进程内直接调用会向上 panic。

REST 核心不写日志，也不提供 `Errors.Report` 或 `Errors.Ignore` 钩子。要记录业务错误，在 `middleware.Errors` 内层安装自己的包装中间件，或在自定义渲染器中写日志。访问日志使用 `middleware.Logger`；它报告自己所在位置的最终逻辑状态，因此放在 Recovery 与 Errors 外层才能记录转换后的 500 或映射状态。响应写入失败时，未提交的响应回到固定安全响应；已经提交则通过 `http.ErrAbortHandler` 中止连接。

## 显式 HTTP 错误

在 HTTP 边界可直接返回带状态的错误。业务层仍可返回普通 error，交给策略映射。

```go
return rest.Error{Status: http.StatusForbidden, Err: err}
```

框架自身返回 `rest.Error` 值。用 `errors.AsType[rest.Error](err)` 提取，或用 `errors.Is` 检查底层原因。自定义错误可实现 `StatusCode() int`；状态解析也识别经过包装的上游错误。若上游状态不应直接传给客户端，显式映射为应用错误。非法状态回退到 500。
