# 本地开发

从模块根目录执行命令，以下 `DIR` 替换成实际相对路径。保留四项 CRUD。动作名匹配 `^[a-z][a-z0-9_]{0,31}$`，不可与其他动作或 CRUD 重名。

1. 在 `rules.go` 的 `package main` 后添加 import 和规则。规则类型为 `domain.Rule`，返回新状态或错误。示例假设只允许归档状态为 ready 的记录。

~~~go
import "example.org/hgc/domain"

func Archive(lead domain.Lead, in domain.Input) (string, error) {
    if in.Reason == "" {
        return "", domain.ErrInvalid
    }
    if lead.State != "ready" {
        return "", domain.ErrConflict
    }
    return "archived", nil
}
~~~

2. 在 `routes.txt` 新增一行 `action archive Archive`。修改绑定时编辑该行，重新生成并检查。禁止手改 `zz_routes.go`，测试会检查它是否与声明同步。

~~~sh
gofmt -w DIR/rules.go
go run ./cmd/hgc gen DIR
go run ./cmd/hgc check DIR
go test ./DIR
~~~

3. 该动作同时绑定 `POST /v1/leads/{id}/archive` 和命令入口。HTTP 用 `X-Tenant-B64` 传租户 UTF-8 字节的无填充 Base64URL 编码（如租户 a 传 YQ），拒绝明文 X-Tenant，JSON 正文含 `version` 和 `reason`。命令从标准输入读 JSON，另需 `tenant` 和 `id`。请使用已存在记录的当前版本。

~~~sh
go run ./DIR apply archive < input.json
~~~
