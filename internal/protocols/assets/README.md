# LED固定字库

`led-glyphs.json`为双棚160×64显示使用的16像素点阵，覆盖固定棚名、数字、单位和缺失值符号。运行时仅需Python标准库，ARM64不依赖旧项目x86 SDK、Pillow或宿主字体。

字形来自[Noto Sans CJK SC Regular](https://github.com/notofonts/noto-cjk/tree/main/Sans/OTF/SimplifiedChinese)，SIL Open Font License 1.1，许可证原文见`OFL.txt`。字库内记录源文件SHA256。字库为衍生点阵数据，并非重新命名字体。

复现：下载官方`NotoSansCJKsc-Regular.otf`，在工作区根使用带Pillow的开发Python环境执行`python shared/generate_led_glyphs.py 字体路径`。产品提供显示内容；其他产品需要额外字符时扩充生成器字符集合并升级公共包。运行时遇到缺字报错，不用方框伪装中文。
