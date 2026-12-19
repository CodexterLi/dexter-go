# Dexter Go 代码规范

> 本规范是 dexter-go 的统一代码标准。
> 基础风格基于 [Google Go Style Guide](https://google.github.io/styleguide/go/) 和 [Uber Go Style Guide](https://github.com/uber-go/guide/blob/master/style.md)。
>
> 语言约定：**代码注释默认使用英文**（GoDoc、行内注释、TODO、proto 注释、SQL 注释、Makefile/YAML/shell 注释）；**所有 `.md` 文档使用中文**。
> 脚手架本身的注释一律英文，已经确定：在这里改代码不用问。 <!-- scaffold-only -->
> <!-- project-only: **新写的注释用什么语言要先问，当前状态：未确认**。AI 编码助手第一次在本项目写业务代码前，先问开发者以后新写的注释用英文还是中文；确认后把这里的状态改成结果（如「已确认：中文」）并删掉这句要求，同时改掉 `AGENTS.md` 里的同一条（两处一致），之后不再问。选定的语言只用在之后新写的功能和业务代码里；项目建出来时带的英文注释一直保持英文，不翻译，改到那些代码时也不换语言。未确认前按英文写。 -->

## 分篇

规范按章分成几篇，章号和小节号在各篇之间连续：别处写「规范 3.2」「6.4」时，按下表找到它所在的那一篇。
第 4、5 章和第 10–12 章是与写法有关、和项目结构无关的部分，在 Go 的两个脚手架里逐字节相同（母本在这里，副本在 `dexter-full`，`make style-check` 比对）。 <!-- scaffold-only -->

| 章 | 所在的篇 |
| --- | --- |
| 1. 项目结构规范、2. 包拆分规范 | [01-项目结构与包拆分](01-项目结构与包拆分.md) |
| 3. 分层架构 | [02-分层架构](02-分层架构.md) |
| 4. 命名规范、5. 代码风格 | [03-命名与代码风格](03-命名与代码风格.md) |
| 6. HTTP 与 API 规范 | [04-HTTP与API](04-HTTP与API.md) |
| 7. 数据库与缓存、8. 日志规范、9. 配置规范 | [05-数据日志与配置](05-数据日志与配置.md) |
| 10. 注释规范、11. 测试规范、12. 性能 | [06-注释测试与性能](06-注释测试与性能.md) |
| 13. 工具链 | [07-工具链](07-工具链.md) |
| 14. 参考 | 本篇 |

## 14. 参考

- [Google Go Style Guide](https://google.github.io/styleguide/go/)
- [Uber Go Style Guide](https://github.com/uber-go/guide/blob/master/style.md)
- [Effective Go](https://go.dev/doc/effective_go)
- [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments)
- [Google API Design Guide — Errors](https://cloud.google.com/apis/design/errors)
