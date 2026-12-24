# M7-F · 发行依赖核对

[当前主线清单](../../plans/m17/dependencies.csv) · [M7 历史清单](../../plans/m7/dependencies.csv) · [复测脚本](../../scripts/m7-licenses.py) · [主模块](../../go.mod) · [上游 Hyperf 许可](../../LICENSE.hyperf)

## M7 核对结果

以下数据保留 M7 当时的构建结果。[M13](../../plans/m13/dependencies.csv) 引入的 Protobuf 包数为 35。[M14](../../plans/m14/README.md) 接入 OpenTelemetry Go SDK，主线构建依赖由 26 个外部模块增加到 34 个，hf 仍只使用其中的 x/mod。

固定目标为 Linux amd64、GOAMD64=v1、CGO_ENABLED=0，使用主模块、默认构建标签，不载入工作区。Go 1.26.12 与 1.27.0 的结果一致。

| 构建范围 | 外部模块 | 外部 Go 包 | 许可及通知文件 |
| --- | ---: | ---: | ---: |
| 主模块实际依赖，含应用、工具及 hf | 26 | 185 | 36 |
| 其中 hf 命令 | 1 | 5 | 2 |

本地分别构建了两个版本的 hf，均通过 go version -m 核对。第三方依赖只有 golang.org/x/mod v0.30.0，对应模块目录的 LICENSE 和 PATENTS 两个文件。CLI 依赖是第一行的子集，两行不相加。Go 自身、Hyperf 来源代码及内嵌模板在此表之外另行核对。

## 清单读法

- 使用 go list -deps ./src/... 与 go list -deps ./src/cmd/hf 解析实际构建依赖。排除主模块自身、标准库、独立实验模块、历史归档和测试专用依赖。例如 go.mod 中的 franz-go/pkg/kadm 只被相关测试及实验引用，未计入。
- 每行对应一个模块内的一份文件。Module 和 Version 为所选模块与版本，GoSum 是 Go 报告的模块校验值。Packages 是整个模块在主构建范围的包数，按模块去重后相加。HF 为 yes 表示该模块出现在 hf 依赖图中。
- File 从模块目录开始，SHA256 对原始文件字节计算。脚本沿各被引入包的目录向上查至模块根目录，核对 LICENSE、LICENCE、COPYING、UNLICENSE、NOTICE、COPYRIGHT 和 PATENTS 等前缀。相同文件在同一模块中只记录一次。
- TextMarkers 是正文片段匹配或文件名线索，仅供人工复查。klauspost/compress 的根文件包含多组文本，另有 3 份子目录文件。清单也记录了 gRPC 的 NOTICE.txt 以及 6 份 PATENTS。按模块和路径计数，即使摘要相同也保留各自出处。

## 复测

在仓库根目录使用已经准备好主模块依赖缓存的 Go 工具链运行。缺少缓存时可先执行 GOWORK=off go mod download。脚本会关闭模块代理，使用只读模块模式。

~~~bash
python3 scripts/m7-licenses.py --check
~~~

可选的二进制核对读取构建信息，不运行待查程序。

~~~bash
out=$(mktemp -d)
GOWORK=off CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOAMD64=v1 \
  go build -trimpath -mod=readonly -buildvcs=false -o "$out/hf" ./src/cmd/hf
python3 scripts/m7-licenses.py --check --hf "$out/hf"
~~~

出现差异时，先检查 go.mod、go.sum、依赖图和涉及的许可文件。确认变更后去掉 --check 重新生成 CSV。脚本遇到未固定版本、模块替换或找不到许可文件时会终止。检查平台和构建标签变更时，需单独核对新目标的依赖图。

## 发行前仍需确认

1. 仓库根目录现有 LICENSE.hyperf 记录 Hyperf 的许可声明。项目自身新增代码与生成模板采用何种许可证，仍需维护者明确决定。本次未新增或修改根许可证。
2. 制作发行包时核对 Go 工具链文件、上游来源声明、hf 直接引入的 x/mod 文件和实际归档内容。还需人工检查各文件头、生成物、内嵌资源及模块级多个条款的适用范围。清单未评定授权范围或条款兼容性。
3. 独立应用引入的额外驱动、脚手架外部依赖、第三方测试工具和容器镜像并未随 hf 二进制计入。实际交付这些内容时，按所选版本与分发形式另行清点。
