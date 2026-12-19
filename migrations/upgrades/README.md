# migrations/upgrades/

本目录存放 Dexter 已部署 PostgreSQL 数据库的一次性升级脚本，例如存量数据回填、约束切换、
危险变更前置检查或不能在空库初始化时执行的数据修复。

新增脚本时在这里登记：

| 脚本 | 用途 |
| --- | --- |
| `20261124_add_passkeys.sql` | 给 passkey 登录上线之前初始化的库补 `passkeys` 表（内容与 `002_passkeys.sql` 相同，可重复执行） |

## 与顶层 migrations 的边界

- `migrations/NNN_description.sql` 描述新建数据库需要依次执行的 schema 变化，也是 sqlc 的
  schema 输入。
- `migrations/upgrades/YYYYMMDD_description.sql` 只服务已经存在的数据，不会被
  `make init-sql` 或 `make sqlc` 读取。
- schema 发生变化时，不能只写 upgrade；必须同时保证顶层 migrations 能把空库初始化到
  当前代码所需的结构。

## 命名

使用 `YYYYMMDD_description.sql`，例如：

```text
20260812_add_user_role.sql
```

同一天有多个脚本时，在日期后增加两位顺序号：

```text
20260812_01_add_user_role.sql
20260812_02_backfill_user_role.sql
```

## 脚本要求

- SQL 注释使用英文，并在头部写清变更目的、前置条件和对应发布版本。
- 默认使用 `BEGIN; ... COMMIT;`；不能放入事务的 PostgreSQL 操作必须明确注明。
- 尽量保持幂等，例如使用 `IF EXISTS`、`IF NOT EXISTS` 或带条件的 `UPDATE`。
- 破坏性变更执行前先检查存量数据；无法安全自动判断时应 `RAISE EXCEPTION`，停止迁移。
- 大表回填需要评估锁、WAL、批次大小和执行时间，不能直接复制到生产执行。
- 不记录数据库密码、连接串、主机 IP、真实用户信息或其它环境敏感数据。
- 每个脚本都要有明确的验证查询和回滚方案；不可逆时必须直接说明。

推荐的脚本头部：

```sql
-- Purpose: Add the users.role column required by release vX.Y.Z.
-- Preconditions: users exists and no application instance writes the new role yet.
-- Rollback: Drop users.role only before the new application version is deployed.
-- Validation: SELECT role, COUNT(*) FROM users GROUP BY role;
```

## 发布流程

1. 更新顶层 schema SQL、sqlc 查询和生成代码。
2. 编写升级脚本，并在生产数据副本或 staging 数据库验证。
3. 执行备份，确认锁表和回滚方案。
4. 如果新代码依赖新结构，先执行数据库升级，再发布应用。
5. 执行验证查询，确认应用日志和关键接口正常。
6. 在发布记录或迁移管理系统中登记执行环境和结果，不在仓库文档中写敏感环境详情。

手动执行：

```bash
psql "$DATABASE_URL" -v ON_ERROR_STOP=1 \
  -f migrations/upgrades/20260812_add_user_role.sql
```

本仓库尚未集成自动迁移追踪工具，因此运维必须明确记录每个环境已经执行过的升级脚本。
