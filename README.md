# HTTP Mock Server

一个轻量级的 HTTP Mock 服务器，使用 Go 标准库编写，无需任何外部依赖。

## 功能特性

- **灵活的匹配规则**：支持请求方法、路径（路径参数和通配符）、请求头、请求体 JSON 字段匹配
- **响应模板**：支持模板变量替换（路径参数、查询参数、请求头、请求体）
- **延迟模拟**：可配置固定延迟或随机延迟范围，模拟网络延迟
- **调用记录**：记录每次请求的详细信息
- **热重载**：配置文件变化自动重载，无需重启服务
- **管理接口**：提供 RESTful API 管理接口

## 快速开始

### 启动服务器

```bash
go run main.go -config rules.json -port 8088
```

参数说明：
- `-config`: 配置文件路径，默认 `rules.json`
- `-port`: 服务器端口，默认 `8088`

## 配置文件格式

配置文件是 JSON 格式，包含一组 mock 规则。

```json
{
  "rules": [
    {
      "id": "rule-id",
      "method": "GET",
      "path": "/users/:id",
      "headers": [
        { "name": "Authorization", "value": "Bearer" }
      ],
      "body": [
        { "field": "name", "value": "test" }
      ],
      "response": {
        "statusCode": 200,
        "headers": {
          "Content-Type": "application/json"
        },
        "body": {
          "id": "{{.PathParam.id}}",
          "name": "User {{.PathParam.id}}"
        }
      },
      "delay": {
        "minMs": 100,
        "maxMs": 300
      },
      "description": "规则描述"
    }
  ]
}
```

### 规则字段说明

| 字段 | 类型 | 说明 |
|------|------|------|
| `id` | string | 规则唯一标识 |
| `method` | string | HTTP 方法，支持 `*` 匹配所有方法 |
| `path` | string | 请求路径，支持路径参数 `:param` 和通配符 `*` |
| `headers` | array | 请求头匹配条件 |
| `body` | array | 请求体 JSON 字段匹配条件 |
| `response` | object | 响应配置 |
| `delay` | object | 延迟配置 |
| `description` | string | 规则描述 |

### 路径匹配

- **路径参数**：`/users/:id` 匹配 `/users/123`、`/users/abc`
- **通配符**：`/api/*` 匹配 `/api/users`、`/api/users/123`、`/api/any/path`

### 模板变量

响应体支持使用 Go 模板语法，可用变量：

| 变量 | 说明 | 示例 |
|------|------|------|
| `{{.Path}}` | 请求路径 | `/users/123` |
| `{{.PathParam.name}}` | 路径参数 | `{{.PathParam.id}}` |
| `{{.QueryParam.name}}` | 查询参数 | `{{.QueryParam.key}}` |
| `{{.Header.name}}` | 请求头 | `{{.Header.Content-Type}}` |
| `{{.Body.field}}` | 请求体字段 | `{{.Body.name}}` |

### 延迟配置

- `minMs`: 最小延迟（毫秒）
- `maxMs`: 最大延迟（毫秒）

如果只设置 `minMs`，则为固定延迟；如果同时设置，则在范围内随机延迟。

## 管理接口

### 列出所有规则

```
GET /mock/rules
```

响应示例：
```json
{
  "count": 4,
  "rules": [...]
}
```

### 查询调用记录

```
GET /mock/records?path=/users
```

参数：
- `path`: 可选，按路径过滤

响应示例：
```json
{
  "count": 2,
  "records": [
    {
      "id": 1,
      "timestamp": "2024-01-01T12:00:00Z",
      "method": "GET",
      "path": "/users/123",
      "matchedRule": "get-user-by-id",
      "responseMs": 150
    }
  ]
}
```

### 清空调用记录

```
POST /mock/reset
```

响应示例：
```json
{
  "status": "ok",
  "message": "Records cleared"
}
```

## 热重载

服务器会每秒检查配置文件的修改时间，当检测到变化时自动重新加载规则，无需重启服务。

## 示例规则

配置文件 `rules.json` 中包含了以下示例规则：

1. **获取用户**：`GET /users/:id` - 演示路径参数和随机延迟
2. **创建用户**：`POST /users` - 演示请求体匹配和模板变量
3. **API 通配符**：`ANY /api/*` - 演示通配符路径匹配
4. **带认证头**：`GET /protected` - 演示请求头匹配
