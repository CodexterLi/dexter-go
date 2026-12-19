# migrations/

本目录维护 Dexter 的 PostgreSQL schema，是空库初始化和 sqlc 生成的 schema 来源。

## 目录职责

| 路径 | 用途 | 自动执行 |
| --- | --- | --- |
| `NNN_description.sql` | 按编号排列的 schema SQL，供空库初始化和 sqlc 读取 | `make init-sql` |
| `seed/` | 可选的系统种子数据 | 否 |
| `upgrades/` | 已部署数据库的一次性升级、回填或修复脚本 | 否 |

`scripts/init_sql.py` 只读取 `migrations/` 顶层的 `*.sql`，不会递归执行 `seed/` 或
`upgrades/`。`sqlc.yaml` 同样只读取顶层 SQL。

## 当前 schema

一张表一个文件（连同它的索引、触发器和注释），按编号顺序执行：

| 文件 | 对象 | 说明 |
| --- | --- | --- |
| `001_init.sql` | `users`、`update_updated_at_column()` | 钱包用户以及更新时间触发器函数 |
| `002_passkeys.sql` | `passkeys` | 用户注册的 passkey（WebAuthn 凭证） |
| `003_api_keys.sql` | `api_keys` | 用户创建的 API Key（程序访问用的凭证） |

主要关系：

```text
users
  ├── passkeys.user_id  (ON DELETE CASCADE)
  └── api_keys.user_id  (ON DELETE CASCADE)
```

- 主键都是应用层生成的 UUIDv7（`UUID` 类型）。
- `users.wallet_address` 是钱包用户的唯一标识。
- `passkeys.credential_id` 是 WebAuthn 凭证 ID（唯一，登录时按它查）；`passkeys.credential` 是凭证记录（公钥、签名计数器、标志位）的 JSON，
  由应用层整体读写，数据库不解析。
- `api_keys.key` 是可公开发送的 Key 标识；API Secret 只保存 bcrypt 哈希
  `secret_hash`，不得保存明文。
- 删除用户会级联删除其 passkey 和 API Key。

## 初始化空库

`make init-sql` 按文件名字典序执行顶层 SQL，并为 `psql` 设置
`ON_ERROR_STOP=1`。需要本机已安装 PostgreSQL client。

优先使用连接字符串：

```bash
DATABASE_URL="postgres://postgres:password@localhost:5432/dexter_db?sslmode=disable" make init-sql
```

也可以使用离散环境变量：

```bash
DB_HOST=localhost \
DB_PORT=5432 \
DB_USER=postgres \
DB_PASSWORD=password \
DB_NAME=dexter_db \
make init-sql
```

只查看将执行的命令：

```bash
python3 scripts/init_sql.py --dry-run
```

每个文件自带 `BEGIN; ... COMMIT;` 且可重复执行（`IF NOT EXISTS`、`CREATE OR REPLACE`），
所以对同一个库重复执行 `make init-sql` 是安全的。但它不是带版本记录的迁移工具：
对已部署数据库的结构变更与数据回填，请走 `upgrades/`。

## 修改 schema

新增或调整数据库结构时：

1. 新增下一个 `NNN_description.sql`，编号使用三位零填充，描述使用英文下划线命名。
   **一张表一个文件**：新表连同它的索引、触发器和注释单独成一个文件，不要追加进 `001_init.sql` 或别的表的文件。
2. 整个文件放在 `BEGIN; ... COMMIT;` 中，语句写成可重复执行的形式（`CREATE TABLE IF NOT EXISTS`、
   `CREATE INDEX IF NOT EXISTS`、`CREATE OR REPLACE TRIGGER`），避免执行一半留下不完整结构。
3. 为表和非显然字段补充英文 `COMMENT ON TABLE` / `COMMENT ON COLUMN`。
4. 同步修改 `services/api/internal/infrastructure/persistence/sqlc/queries/` 下的查询。
5. 运行 `make sqlc`，再运行 `make fmt`、`make lint` 和 `make test`。
6. 如果数据库已经部署，单独准备 `upgrades/` 脚本并按发布流程人工执行。

不要只修改 sqlc 生成文件；`queries/*.sql` 和本目录的 schema SQL 才是生成输入。

## SQL 约定

- SQL 注释和数据库对象注释使用英文；Markdown 文档使用中文。
- 表名、列名和索引名使用 `snake_case`。
- 主键默认使用应用层生成的 UUIDv7（`UUID` 类型，标准库 `uuid.NewV7()`）。
- 时间字段使用 `TIMESTAMPTZ`，创建时间默认 `NOW()`。
- 外键删除策略必须显式选择 `CASCADE`、`RESTRICT` 或 `SET NULL`。
- 唯一性和业务约束尽量交给 PostgreSQL 保证，不只依赖应用层校验。
- 密码、API Secret、私钥和 token 不得以明文进入 schema、seed 或升级脚本。
- 不在 schema SQL 中写环境地址、真实账号或业务测试数据。

## 存量数据库

本仓库目前没有迁移版本表，也没有自动判断“哪些脚本已执行”。对已经部署的数据库：

- 不要重新运行全部 `migrations/*.sql`。
- 先备份并在数据库副本验证升级脚本。
- 只执行本次发布对应的 `upgrades/YYYYMMDD_description.sql`。
- 应用依赖新列或新约束时，默认先升级数据库，再发布应用。

详细要求见 [upgrades/README.md](upgrades/README.md)。
