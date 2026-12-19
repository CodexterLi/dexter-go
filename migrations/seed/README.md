# migrations/seed/

本目录预留给 Dexter 运行所必需、且适合用 SQL 表达的系统种子数据。

当前 schema 不依赖任何内置角色、默认用户或平台配置，因此本目录暂时没有 SQL 文件。

## 执行方式

`make init-sql` 当前只执行 `migrations/` 顶层的 `*.sql`，不会自动执行本目录。
需要种子数据时，应在完成 schema 初始化后显式执行：

```bash
psql "$DATABASE_URL" -v ON_ERROR_STOP=1 -f migrations/seed/001_description.sql
```

如果未来要把 seed 纳入标准初始化流程，需要同时修改：

- `scripts/init_sql.py`
- 根目录 `Makefile` 的命令说明
- `README.md` 和 `migrations/README.md`

## 收录标准

只有同时满足以下条件的数据才放在这里：

- 所有环境都需要，缺失时应用无法正常工作。
- 内容不依赖部署环境、真实用户或外部服务账号。
- 可以安全、幂等地重复执行。
- 不包含密码、API Secret、私钥、token 或其它敏感值。

适合的例子是固定权限、稳定枚举映射或系统级默认配置。不适合放入本目录的内容包括：

- 示例用户、测试钱包和演示 API Key。
- 开发环境专用数据。
- 需要随机 ID、密码哈希或外部 API 调用才能创建的数据。
- 线上数据修复或一次性回填；这类脚本应放在 `migrations/upgrades/`。

## 文件约定

- 文件名使用 `NNN_description.sql`。
- 脚本应使用 `ON CONFLICT DO NOTHING`、`ON CONFLICT ... DO UPDATE` 或等价方式保证幂等。
- 固定 ID 只有在应用协议明确依赖时才使用，并在 SQL 头部说明原因。
- SQL 注释使用英文，说明依赖的 schema 文件和缺失该数据的影响。
