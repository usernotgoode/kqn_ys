# 仰邦LED显示屏协议

跨产品协议正文。标准名为“仰邦LED显示屏”；实现保留旧代码BX-6E1X/6代160×64单色布局。依据`old_ref/ahm/ahm/hal/ledonbon.py`及既有实际应答；未找到独立厂家手册，不将旧注释视为新设备验收。

协议ID`onbon_bx6_serial`；公共模块`ihmeng_core.equipment.protocols.onbon_frames`和`onbon_display`。此为专用串口协议，9600/8N1，不是Modbus，不生成RTU透传TCP变体。帧为A5×8前导、小端16字节头、F0版本、设备类型0474、CRC16/ARC初值0、5A结束符；A5/A6/5A/5B必须转义。

动态区描述63字节；1bpp、每4字节反序、0点亮。`read_display(device, now, lines)`接收产品提供的四行文本，不选择产品传感器。固定字库及OFL许可证随wheel打包，复现脚本为`shared/generate_led_glyphs.py`，字符覆盖范围见公共包assets说明；运行时不用Pillow或宿主字体。

首次清场与全帧分两轮执行；最短30秒，变化发全帧、不变发ping，每300秒全量刷新；同一串口存在运动控制活动时重帧自动让路并降级为短ping保活。失败由调度周期重发当前内容；退出不发送清场或其他指令。帧最大2800字节，响应缓冲4096字节，发送窗口按波特率计算，加0.8秒响应期限，短写/超时关闭连接，不无限flush。

校验屏号、主机地址8000、卡类型、版本、长度、CRC与ACK/NACK；兼容现场A2/80查询、A0/00通用ACK和旧A0/80，以及匹配原命令的专属应答。拒绝错误状态与NACK。通用ACK无命令序号，必须隔离事务和清理旧输入，不能识别任意迟到ACK。

`good`只证明本次通信，`feedback_scope=display_ack`、`feedback_confirmed=false`；缓存不续期采样，ACK不代表实体画面通过。产品权限、四行内容、地址、使用关系与现场结果见[双棚养生系统接入](../../产品/双棚养生系统/设备接入/设备清单.md#仰邦显示屏)。
