# staru/ —— StarU 语言运行时库（归档副本）

这三个 `.staro` 是 **StarU**（star 系列中做「自然语言 → 3D 模型」的语言）的运行时库。
按铁律 M 的要求在这里留一份归档；**权威源码位置**：

    D:\starc\staru\staro    ├── noyau.staro     内存 / 控制台 / 字符串 / 整数与定点数转文本 / 文件写入
    ├── nombre.staro    定点小数四则、开方、正弦、余弦（全整数运算实现）
    └── scene.staro     网格、六种基本体、OBJ/STL 导出
         （2026-11-11 新增 S_box_rot/S_petale/S_engrenage/S_cristal 四个手造几何函数
          + S_qianji_* 整伞组装，千机伞示例见 D:\starc\staru\exemples\qianji.staru）

编译器：`D:\starc\staru\compiler\staruc.exe`（C 实现，直出 PE32+ `.sc`，零运行时）
说明：`D:\starc\staru\README.md`

注意：这些文件属于 **StarU 语言**，不是 StarC 的 `.staro`（关键字、语法都不一样，互不通用）。
