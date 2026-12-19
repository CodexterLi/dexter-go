# Dexter Go 代码规范

> 本规范是 dexter-go 的统一代码标准。
> 基础风格基于 [Google Go Style Guide](https://google.github.io/styleguide/go/) 和 [Uber Go Style Guide](https://github.com/uber-go/guide/blob/master/style.md)。
>
> 语言约定：**`docs/` 下的文档用中文**（包括 `docs/api/*.yaml` 里的说明文字）；**其他一律英文**：代码注释（GoDoc、行内注释、TODO、proto/SQL/Makefile/YAML/shell 注释）、脚本、配置、`AGENTS.md`、`docs/` 以外的 README、提交信息。`README.md` 为英文，`README.zh-CN.md` 是它的中文镜像，两份保持同步。
> 这一条对脚手架和用它建出的新项目都已确定：一律按英文写，不用问。 <!-- scaffold-only -->
> <!-- project-only: 这一条已经确定：新写的代码和注释也一律用英文，不用问。 -->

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
