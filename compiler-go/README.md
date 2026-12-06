# starcc-go —— StarC 编译器（Go 重写版）

> 一键跨 30+ 操作系统架构的 StarC 编译器。**只保留关键字，零内建函数**，
> 直出原生机器码容器，**全程不调用 gcc / as / ld / link.exe / 任何其他编译器**。

| 目标 | 容器 | 导入机制 |
|---|---|---|
| windows | PE32+ (.exe) | IAT（`kernel32.dll!Func` 等） |
| linux   | ELF64         | PLT / GOT.PLT 懒绑定（`libc.so.6!write` 等） |
| mac     | Mach-O64      | `__got` + dyld bind 操作码（`libSystem.B.dylib!write` 等） |

## 用法

```bash
starcc-go <源1.starc> [源2.starc ...] [-o 输出] [-target windows|linux|mac] [-v] [--dll]
```

- 多文件按命令行顺序合并编译（`.starc` 主程序 + `.staro` 库文件）。
- `-target` 默认跟随宿主系统；产物为对应平台的**原生可执行文件**。
- `--dll` 产出 Windows DLL（需源码含 `export "函数名"` 声明）。

## 编译本编译器（30+ 操作系统架构）

本仓库**只提供源码**，用户用自己的 Go 工具链编译对应版本：

```bash
# 交叉编译任意架构，例如 macOS ARM64:
GOOS=darwin GOARCH=arm64 go build -o starcc-go-darwin-arm64 .

# 或直接运行全部 30+ 架构矩阵:
bash build_matrix.sh
```

支持架构矩阵见 [`build_matrix.sh`](build_matrix.sh)：windows / linux / mac / freebsd /
netbsd / openbsd / dragonfly / solaris / illumos / aix / plan9 / android / ios /
js / wasip1 等共 30+ 组 GOOS×GOARCH。

## 设计要点

- **只保留关键字**（Funktion / Ende / Solange / Wenn / dann / Sonst / Ausgeben /
  gebe_zurueck / wahr / falsch / und / oder / nicht / linx / Lux-o / Lux-u / Lux-r /
  Parallel / export），**零内建函数**——连字符串、简单 ± 都不预留。
  一切能力由 `.staro` 内部实现并经 `linx` / `Lux-o` / `Lux-u` / `Lux-r` 导入。
- **零外部工具链**：词法 → 语法 → x86-64 机器码直出 → 容器手工拼装，无汇编文本、无链接器。
- 机器码发射：REX 前缀 + ModRM/SIB + RIP 相对寻址，标签/回填表管理跨段引用。
- 值表示：INT = 64 位整数；STR = 指针 → `{int64 len; char bytes[]}`；ARR = 指针 → `{int64 len; int64 elem[]}`。
- ABI：windows 走 Win64（rcx/rdx/r8/r9 + 影子区），linux/mac 走 SysV（rdi/rsi/rdx/rcx/r8/r9）。
- 基础库依赖仅为系统自带：kernel32.dll / libc.so.6 / libSystem.B.dylib。

## 仓库根的 AI_RULES.md

使用任何 AI 参与本项目前，**必须先阅读并遵守根目录 [`AI_RULES.md`](../AI_RULES.md)**
（StarC 禁忌，违反即暂停）。
