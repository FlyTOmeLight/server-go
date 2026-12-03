# Logger 迁移说明

`(*Logger).Close()` 现在返回 `error`，符合 `io.Closer` 接口。返回值汇总各输出的同步和文件关闭错误。调用方可以在退出时处理该错误。重复关闭会返回第一次关闭的结果。

直接调用 `log.Close()` 或使用 `defer log.Close()` 仍可编译，返回值会被忽略。向 `t.Cleanup` 等接受 `func()` 的 API 传递关闭回调时，用闭包适配签名。

```go
t.Cleanup(func() {
    if err := log.Close(); err != nil {
        t.Error(err)
    }
})
```
