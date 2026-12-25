# Controller 设计草案

当前示例使用函数 Handler。本文只讨论未来用户项目里的 Controller 写法，不提供框架基类、自动注册或资源路由。

## 何时引入

一组路由长期共享同一项业务依赖时，可以用普通 Go 结构体保存依赖。单一健康检查继续用函数。控制器由应用装配，每个应用持有自己的实例，并发请求之间不共享请求数据。

## 目标写法

以下代码仅用于讨论。假设业务包以后提供 Service 和 Find 方法。

```go
type Controller struct {
    users *user.Service
}

func New(users *user.Service) *Controller {
    return &Controller{users: users}
}

func (h *Controller) Show(c *rest.Context) error {
    found, err := h.users.Find(c.Req.Context(), c.Req.Param("id"))
    if err != nil {
        return err
    }

    return c.JSON(found)
}
```

路由注册时传入方法值，编译器检查它是否符合 rest.Handler 签名。

```go
users := controllers.New(service)
r.Get("/users/{id}", users.Show).Name("users.show")
```

## 生命周期

路由注册在创建 REST 引擎之后、第一次请求之前直接执行，此时可传入已经构建好的依赖。配置、可信代理和全局中间件在 `rest.New` 时校验；路由声明在第一次请求时编译成中间件管线，成功后冻结路由表，失败则独立引擎返回 503，不进入业务处理。使用 `luna.App` 时，启动阶段先编译路由，再构建 `luna.Options.Services`。因此服务构造器不能指望取得尚未注册的路由或在其中补充路由声明。涉及连接池等外部资源时，需要先确定构造失败、声明错误和正常退出时的关闭责任，再决定装配方式。

## 将来实现前的验收条件

- 同一业务方法可直接在测试中替换其依赖，不读取全局实例。
- Handler 只返回业务错误，由应用统一映射 HTTP 状态。
- 请求路径上无需反射查找方法、按名称解析服务或重新构造控制器。
- 先通过真实路由证明重复代码值得抽取，再独立评估 Resource 的必要性。
