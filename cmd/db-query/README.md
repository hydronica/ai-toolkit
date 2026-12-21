# db-query

Read-only CLI for querying configured databases. Returns JSON, CSV, or a terminal table.

Supported: Oracle, Postgres, MySQL, SQLite, BigQuery, MongoDB.

## Install

```bash
make db-query          # from repo root → ~/.cursor/ai-toolkit/db-query by default
go install .           # from this directory
```

## Configuration

```bash
cp config.example.toml config.toml
```

Loads `config.toml` from the binary's directory by default.

Each `[[databases]]` entry needs a unique `name` and `type`. If only one database is configured, `-db` is optional.

### Flags

| Flag | Default | Description |
|------|---------|-------------|
| `-db` | | Database name from config |
| `-query` | | Query text (or pipe via stdin) |
| `-format` | `json` | `json`, `csv`, or `table` |
| `-limit` | `1000` | Max rows (`0` = unlimited). For `-list-schema`, max objects |
| `-timeout` | `5m` | Query timeout |
| `-list-dbs` | | List configured databases and exit |
| `-list-schema` | | List tables, views, or collections and their columns |
| `-list-collections` | | Deprecated alias of `-list-schema` |
| `-ping` | | Test connection and exit |
| `-dataset` | | BigQuery: default dataset for unqualified tables |
| `-mcp` | | Start MCP stdio server |

## Usage

### SQL (Oracle, Postgres, MySQL, SQLite, BigQuery)

Single read-only `SELECT` or `WITH` statement. Write keywords and multiple statements are blocked.

```bash
db-query -db mySQL -list-schema
db-query -db mySQL -query "SELECT id, name FROM users LIMIT 5"
db-query -db bigQuery -list-schema -dataset analytics
db-query -db bigQuery -query "SELECT count(*) FROM events" -format csv > out.csv
echo "SELECT 1" | db-query -db mydb
```

### MongoDB

Uses JSON queries with `collection`, `filter`, `projection`, `sort`, `limit`, or `pipeline`:

```bash
db-query -db mongo -list-schema
db-query -db mongo -query '{"collection":"Report","filter":{"active":true},"limit":10}'
db-query -db mongo -query '{"collection":"Jobs","pipeline":[{"$match":{"status":"done"}}]}'
```

Write stages (`$out`, `$merge`) are rejected.

## Output

```json
{"columns":["id","name"],"rows":[{"id":1,"name":"alice"}],"row_count":1,"truncated":false}
```

stdout: JSON/CSV/table. stderr: errors. Exit 0 on success, 1 on failure.

## MCP Server

Pass `-mcp` to start a stdio JSON-RPC server exposing the same functionality as native MCP tools.

Add to `.cursor/mcp.json`:

```json
{
  "mcpServers": {
    "db-query": {
      "command": "${userHome}/.cursor/ai-toolkit/db-query",
      "args": ["-mcp"]
    }
  }
}
```

Place `config.toml` beside the binary. Tools: `list_databases`, `list_schema`, `run_query`, `ping_database`. `list_collections` is a deprecated alias of `list_schema`.

## Development

```bash
go test ./...
make db-query
```
