# Luna 错误处理

Handler 和中间件返回原始 error。应用在 luna.Options.Errors 中配置规则；直接使用 rest.Kernel 时，对 kernel.Errors 字段应用同一个配置函数。以下函数可传给两个入口。

```go
func register(e *rest.Errors) {
    e.Map(user.ErrNotFound, http.StatusNotFound)
    e.Map(user.ErrDuplicate, http.StatusConflict)

    e.RenderFor(user.ErrDuplicate, func(c *rest.Context, err error) error {
        return c.JSON(map[string]string{"message": "邮箱已注册"})
    })

    e.Render = func(c *rest.Context, err error) error {
        if c.StatusCode() == http.StatusUnprocessableEntity {
            return rest.DefaultErrorHandler(c, err)
        }

        return c.JSON(map[string]any{
            "code": c.StatusCode(),
            "message": http.StatusText(c.StatusCode()),
            "request_id": middleware.RequestIDFrom(c.Req.Context()),
        })
    }
}
```

## 显式 HTTP 错误

在 HTTP 边界可直接返回带状态的错误。业务层仍可返回普通 error，交给应用通过 Map 映射。

```go
return rest.Error{Status: http.StatusForbidden, Err: err}
```

框架自身返回 rest.Error 值。用 errors.AsType[rest.Error](err) 提取它，或用 errors.Is 检查底层原因。自定义错误可实现 StatusCode() int。状态解析也识别第三方错误的这个方法，包括经过包装的上游错误。若上游状态不应直接传给客户端，请显式映射为应用错误。仅接受标准 4xx 和 5xx，非法状态回退到 500。

## 规则与迁移

- Map 与 RenderFor 分别按注册顺序取第一个 errors.Is 匹配项。上例重复邮箱返回 409 和自定义消息，用户不存在返回 404 和统一格式。
- 以前 Map 命中后直接返回标准 JSON。现在它只选择状态，未匹配 RenderFor 时会进入全局 Render。Render 为 nil 时使用内置 JSON 响应。
- 将旧的 `e.Default(fn)` 改为 `e.Render = fn`，将 `e.Render(target, fn)` 改为 `e.RenderFor(target, fn)`。
- 渲染器获得原始错误和预设状态。需要覆盖时显式调用 c.Status。直接 Write 也使用预设状态。返回 nil 却未声明任何响应会触发安全的 500 兜底。
- 未配置映射时，执行期限超时为 503，验证错误为 422，随后按错误链中首个 StatusCode() 分类，请求超限为 413，网络读超时为 408，其他错误为 500。默认 JSON 不公开内部错误详情。
- Ignore 和 Report 控制错误报告。正常 4xx 不触发服务端错误报告。渲染或写入失败会单独报告，已提交的响应不会被重写。
