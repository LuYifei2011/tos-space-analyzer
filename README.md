# 存储空间分析器 · Storage Analyzer

TOS 7 桌面原生应用。选择多个共享文件夹查看空间分布，用中文或英文找出长期未修改的大文件，比较重复内容，并在不改动原件的情况下预演空间变化。生产服务使用独立的非 root 应用账号、systemd socket 和当前 TOS 登录用户的文件接口。

[下载安装包](https://github.com/LuYifei2011/tos-space-analyzer/releases) · [隐私说明](docs/PRIVACY.md) · [反馈问题](https://github.com/LuYifei2011/tos-space-analyzer/issues)

![使用合成数据展示矩形树图、分类统计和最大文件](screenshots/analysis.png)

[查看旭日图](screenshots/sunburst.png) · [查看空间探索与预演](screenshots/query.png)

## 安装和使用

1. 在 TOS 7 应用中心手动安装与设备对应的单包 Deb。x86_64 选 amd64，aarch64 选 arm64。启用后从桌面打开“存储空间分析器”。服务不占用额外 TCP 端口。
2. 勾选一个或多个共享。用右侧箭头进入子目录，仅选需要的范围。点击“开始扫描”。扫描中可浏览已统计内容或停止，部分结果和读取失败会单独标注。
3. 在目录树中展开多个分支，或点击矩形树图、旭日图进入目录。点击文件列表的名称，图表会定位并高亮对应文件。拖动图表下方分隔条调整大小。统计栏可切换类型、扩展名、修改时间和大小。
4. 在“空间探索”输入「影视目录下，超过两年没有修改、单个大于 5GB 的 MKV 文件，一共占用了多少空间？」。查询覆盖所有扫描目录，结果上方显示条件、总量与文件数。也可以使用“筛选”在当前目录内组合多个条件。详见[查询语法](docs/EXPLORE.md)。
5. “重复文件”页点击“开始查重”，会跨整个扫描范围读取候选文件。仅整文件 SHA-256 相同且复核通过才成组。重复空间按每组保留一份计算。大文件可能耗时，随时可以停止。
6. 勾选文件加入预演。底部显示所有扫描目录的逻辑大小、选中量和预计剩余量。勾选“预览移除后分布”可让图表、统计和文件列表按排除后的集合重排，支持最多一万个选中项。取消勾选即可还原。应用没有文件删除、移动或改写接口。
7. “导出报告”下载单个 HTML 文件，断网后仍可下钻、排序、搜索和预演。保留当前范围的原始统计、预演选择、最多 800 个图表节点和前 500 个最大文件的路径。导出后请自行保管，避免泄露文件名。

**计量口径**　容量按文件逻辑字节数相加，1 GB 为 10 亿字节。相同路径只统计一次，不跨路径去重硬链接。压缩、稀疏文件、硬链接、去重和快照均会影响卷的实际可用空间。目录的大小包含其下全部文件，父子目录的排行不能再相加。空目录指可见内容为空且完整列举成功的目录。跳过符号链接、以 @ 开头的系统项、#recycle 和不受 TOS 文件接口支持的路径。扫描期间文件变化可能影响结果，建议在写入较少时复扫。

## 快速验收

使用普通账号选择两个已获读权限的测试目录，其中各有一份内容相同的非空测试文件。开始扫描，在文件列表选中一项，核对矩形树图与旭日图定位。打开“重复文件”并开始查重，确认两个路径在同一组。勾选其中一份做移除预演，核对预计剩余量。导出报告并断网打开，确认可检索测试文件。回到 TOS 文件管理，原件应保持不变。

应用不创建持久化数据目录。扫描索引在内存中保留，闲置约 30 分钟或服务停止时释放。下载到浏览器的报告需自行删除。

## 本地开发与验证

需要 Node.js 24、Go 1.27.4、Python 3.10+。使用已准备好的独立测试目录，仅开发模式接受本机路径。开发服务只监听回环地址，默认 http://127.0.0.1:18947 。

```sh
npm ci
go mod download
npm run build
npm run dev:server -- --files-root /absolute/path/to/test-folders
```

```sh
npm test
go vet ./...
SPACE_SCALE=1 GOMAXPROCS=2 GOMEMLIMIT=360MiB go test -run TestMillion -count=1 -v ./server
python3 scripts/build-package.py amd64 --release
python3 scripts/build-package.py arm64 --release
python3 scripts/verify-package.py build/*.deb
```

打包需 dpkg-deb。[架构与开发](docs/DEVELOPMENT.md) · [性能记录](docs/PERFORMANCE.md) · [贡献与验收](docs/ACCEPTANCE.md) · [隐私](docs/PRIVACY.md) · [MIT 许可证](LICENSE) · [第三方软件](THIRD_PARTY_NOTICES.md)

维护者 [LuYifei2011](https://github.com/LuYifei2011)。反馈请注明机型、TOS 版本、架构、应用版本和脱敏后的复现步骤。请勿附带登录凭据或未经脱敏的报告。
