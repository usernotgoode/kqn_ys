import assert from 'node:assert/strict';
import {createServer} from 'vite';
import {createSSRApp,h} from 'vue';
import {renderToString} from 'vue/server-renderer';
const server=await createServer({server:{middlewareMode:true,hmr:false,watch:null}});
const originalFetch=globalThis.fetch; let requests=0;
globalThis.fetch=()=>{requests++;throw new Error('渲染验证禁止网络请求');};
try {
 const {default:Realtime}=await server.ssrLoadModule('/src/views/RealtimeView.vue');
 const {default:Devices}=await server.ssrLoadModule('/src/components/FrontDeviceControls.vue');
 const {default:RearPanel}=await server.ssrLoadModule('/src/components/RearSprayPanel.vue');
 const {default:Vfd}=await server.ssrLoadModule('/src/components/VfdFeedback.vue');
 const {backend,controlBlockReason}=await server.ssrLoadModule('/src/console/backend.ts');
 const {devices:equipmentList}=await server.ssrLoadModule('/src/console/equipment.ts');
 const {sheds,preferences}=await server.ssrLoadModule('/src/console/state.ts');
 const {frontControlDrafts,frontDevices}=await server.ssrLoadModule('/src/console/frontControls.ts');
 const render=(component=Realtime,props={})=>renderToString(createSSRApp({render:()=>h(component,props)}));
 const button=(html,label)=>{
  const match=[...html.matchAll(/<button\b([^>]*)>([\s\S]*?)<\/button>/g)].find(m=>m[2].trim()===label || m[1].includes(`aria-label="${label}"`));
  assert.ok(match,`缺少按钮：${label}`);return match[1];
 };
 const trolleySelect=html=>html.match(/<select[^>]*aria-label="台车编号"[^>]*>[\s\S]*?<\/select>/)?.[0] ?? '';
 const reset=()=>{
  Object.assign(backend,{connected:true,healthy:true,unlocked:true,acquisitionOnly:true,controlAvailable:false,automaticAvailable:false,rearInstrumentsInstalled:false,manualOutputs:[],maintenance:false,updating:false,values:{},emergency:{active:false,status:'idle',items:{}}});
  Object.assign(sheds.front,{mode:'auto',running:false,beam:'',trolley:null,taskRecipe:null});
  Object.assign(sheds.rear,{mode:'auto',running:false,beam:'',trolley:null,taskRecipe:null,elapsed:0,stageDuration:0,motionPhase:null,motionDetail:null,fault:null,faultMessage:null,lastTaskSummary:null});
  preferences.allowRemote=false;
  sheds.front.manualDevices={}; sheds.front.cycles={};
  for(const draft of Object.values(frontControlDrafts))Object.assign(draft,{mode:'auto',enabled:false,opening:0});
 };
 reset(); let html=await render();
 assert.doesNotMatch(html,/运行模式|自动模式|手动模式|急停|不关联梁片|选择台车/);
 assert.doesNotMatch(html,/aria-label="最高目标温度"|aria-label="升温段持续时间"/);
 for(const label of ['升温段','恒温段','降温段','瞬时流量','养护循环','工艺设置','雾化供水电磁阀','喷淋电磁阀','A侧雾化器','B侧雾化器','电动球阀','流量计'])assert.ok(html.includes(label));
 assert.doesNotMatch(html,/养护循环连接状态/);
 assert.equal((html.match(/value=""[^>]*>—<\/option>/g)||[]).length,2);
 assert.match(trolleySelect(html),/<option value="1">1号台车<\/option>/);
 for(let n=1;n<=8;n++)assert.ok(html.includes(`${n}号台车`));
 assert.doesNotMatch(button(html,'开始养生'),/disabled/); // 允许点开故障说明。
 assert.doesNotMatch(html,/结束养生|停止循环|启动循环|开始循环|结束循环/);
 assert.doesNotMatch(button(html,'工艺设置'),/disabled/);
 assert.match(html,/>工艺设置<\/span>/);
 assert.equal(frontDevices.find(d=>d.label==='A侧雾化器').id,'front.atomizer1');
 assert.equal(frontDevices.find(d=>d.label==='B侧雾化器').id,'front.atomizer2');
 assert.equal(frontDevices.find(d=>d.label==='喷淋电磁阀').id,'front.spray');
 assert.equal(frontDevices.find(d=>d.label==='流量计').kind,'flow');
 for(const id of Object.keys(frontControlDrafts)) assert.equal(frontControlDrafts[id].mode,'auto');
 // 1. 待机未启动养生时：控制方式固定显示“手动”且下拉禁用，手动操作控件与起停时间直接可用
 frontControlDrafts['front.atomizer1'].enabled=true;
 backend.values={'front.atomizer1':{quality:'good',values:{enabled:false}},'front.valve':{quality:'good',values:{opening:37}},'front.flow':{quality:'good',values:{flow:12.34}}};
 html=await render(Devices);
 assert.match(html,/<select[^>]*value="manual"[^>]*aria-label="A侧雾化器控制方式"[^>]*disabled[^>]*>/);
 assert.match(html,/<button[^>]*aria-label="A侧雾化器手动开关"[^>]*aria-checked="false"[^>]*>/); // 反馈优先于草稿。
 assert.doesNotMatch(html.match(/<button[^>]*aria-label="A侧雾化器手动开关"[^>]*>/)[0],/disabled/);
 assert.doesNotMatch(button(html,'A侧雾化器手动起停时间'),/disabled/);
 assert.doesNotMatch(button(html,'B侧雾化器手动起停时间'),/disabled/);
 assert.doesNotMatch(button(html,'喷淋电磁阀手动起停时间'),/disabled/);
 assert.ok(html.includes('>关</span>')&&html.includes('37 %')&&html.includes('12.34 m³/h')); // 草稿不能冒充反馈。
 // 2. 自动养生运行中：默认全部进入“自动”，控制方式下拉可选；单设备切“手动”仅解锁该设备，不影响其他自动设备
 sheds.front.running=true; sheds.front.manualDevices={'front.atomizer1':true};
 html=await render(Devices);
 assert.doesNotMatch(html.match(/<select[^>]*aria-label="A侧雾化器控制方式"[^>]*>/)[0],/disabled/);
 assert.doesNotMatch(html.match(/<select[^>]*aria-label="B侧雾化器控制方式"[^>]*>/)[0],/disabled/);
 assert.doesNotMatch(html.match(/<button[^>]*aria-label="A侧雾化器手动开关"[^>]*>/)[0],/disabled/);
 assert.doesNotMatch(button(html,'A侧雾化器手动起停时间'),/disabled/);
 assert.doesNotMatch(html,/B侧雾化器手动起停时间/);
 assert.doesNotMatch(html,/喷淋电磁阀手动起停时间/);
 assert.match(html.match(/<button[^>]*aria-label="B侧雾化器手动开关"[^>]*>/)[0],/disabled/);
 assert.equal(backend.values['front.atomizer1'].values.enabled,false);
 assert.equal(sheds.front.atom1,false);
 assert.equal(frontControlDrafts['front.atomizer2'].mode,'auto');
 sheds.front.running=false; sheds.front.manualDevices={};
 backend.values['front.valve'].stale=true; assert.ok(!(await render(Devices)).includes('37 %'));
 backend.values['front.valve'].stale=false;backend.values['front.valve'].quality='simulated';assert.ok(!(await render(Devices)).includes('37 %'));
 reset(); backend.connected=backend.healthy=false;html=await render();
 assert.doesNotMatch(button(html,'开始养生'),/disabled/);assert.match(button(html,'工艺设置'),/disabled/);
 assert.ok(html.includes('连接已断开'));
 reset(); Object.assign(backend,{acquisitionOnly:false,controlAvailable:true,automaticAvailable:true});
 html=await render(); assert.doesNotMatch(button(html,'开始养生'),/disabled/);
 for(const mode of ['auto','manual']) {sheds.front.mode=mode;assert.doesNotMatch(await render(),/运行模式|自动模式|手动模式|急停/);}
 backend.maintenance=true;assert.doesNotMatch(button(await render(),'开始养生'),/disabled/);
 backend.maintenance=false;preferences.allowRemote=true;assert.doesNotMatch(button(await render(),'开始养生'),/disabled/);
 reset();sheds.front.running=true;sheds.front.trolley=8;
 sheds.front.taskRecipe={stages:[1,2,3].map((n,i)=>({name:['heating','holding','cooling'][i],duration_seconds:n*3600}))};
 for(let i=0;i<3;i++){
  sheds.front.stageIndex=i;html=await render();
  assert.equal((html.match(/aria-current="step"/g)||[]).length,1);
  assert.match(html,/已运行/);
  assert.doesNotMatch(html,/本轮时长|本阶段/);
  assert.doesNotMatch(html,/开始养生|启动循环|开始循环|结束循环/);assert.doesNotMatch(button(html,'工艺设置'),/disabled/);
  assert.doesNotMatch(button(html,'结束养生'),/disabled/);
  assert.match(button(html,'结束养生'),/class="danger cycle-button"/);
  assert.match(trolleySelect(html),/^<select[^>]*aria-readonly="true"[^>]*>/);
  assert.doesNotMatch(trolleySelect(html),/^<select[^>]*\sdisabled/);
  assert.match(trolleySelect(html),/<option value="1" disabled>1号台车<\/option>/);
  assert.match(trolleySelect(html),/<option value="8" selected>8号台车<\/option>/);
  assert.match(html,/停止养护后可更改/);
 }
 backend.healthy=false;assert.match(button(await render(),'结束养生'),/disabled/);
 reset();sheds.front.beam='REMOVED';assert.ok((await render()).includes('原关联梁片 · REMOVED'));
 reset();backend.values={'rear.vfd1':{quality:'good',values:{frequency:37.5}},'rear.vfd2':{quality:'disabled',values:{}}};
 assert.ok((await render(Vfd)).includes('37.5'));backend.values['rear.vfd1'].stale=true;assert.ok(!(await render(Vfd)).includes('37.5'));
 backend.values['rear.vfd1'].stale=false;backend.values['rear.vfd1'].values.frequency=0;assert.ok((await render(Vfd)).includes('0.0'));
 backend.connected=false;assert.ok(!(await render(Vfd)).includes('0.0'));
 reset();backend.emergency.active=true;assert.equal(controlBlockReason.value,'正在执行急停');
 reset();assert.ok(!(await render(RearPanel)).includes('流量计'));
 backend.rearInstrumentsInstalled=true;
 equipmentList.splice(0,equipmentList.length,{id:'rear.flow',enabled:true});
 backend.values={'rear.flow':{quality:'good',values:{flow:5.6}}};
 html=await render(RearPanel);
 assert.ok(html.includes('电动球阀')&&html.includes('流量计')&&html.includes('5.60 m³/h'));
 equipmentList[0].enabled=false;
 assert.ok(!(await render(RearPanel)).includes('5.60 m³/h'));
 // 3. 低温棚与高温棚一致：未启动自动模式时默认固定为“手动”且无需再切下拉框，取消变频器2，提供正向/反向+三档频率+停止、电磁阀与电动球阀手动控件
 reset();
 Object.assign(backend,{acquisitionOnly:false,controlAvailable:true,rearInstrumentsInstalled:true,manualOutputs:['rear.frequency1','rear.water','rear.valve'],outputs:{'rear.frequency1':-35}});
 sheds.rear.running=false; sheds.rear.mode='auto'; sheds.rear.manualDevices={};
 equipmentList.splice(0,equipmentList.length,
  {id:'rear.vfd1',enabled:true},
  {id:'rear.water',enabled:true},
  {id:'rear.valve',enabled:true},
  {id:'rear.left.slow',enabled:true},
  {id:'rear.right.stop',enabled:true},
 );
 backend.values={
  'rear.vfd1':{quality:'good',values:{frequency:35}},
  'rear.water':{quality:'good',values:{enabled:false}},
  'rear.valve':{quality:'good',values:{opening:0}},
  'rear.left.slow':{quality:'good',values:{triggered:true}},
  'rear.right.stop':{quality:'good',values:{triggered:false}},
 };
 const rearPanelHtml=await render(RearPanel);
 assert.doesNotMatch(rearPanelHtml,/上一页|下一页|低温棚设备分页|变频器 2|变频器2|行程开关 1|行程开关 2|行程开关 3|行程开关 4|已触发|未触发/);
 for(const text of ['变频器','向后','向前','低档 20Hz','中档 35Hz','高档 50Hz','停止','电磁阀','电动球阀','流量计','前行程开关','后行程开关'])assert.ok(rearPanelHtml.includes(text),`低温棚列表缺少设备或档位：${text}`);
 assert.match(rearPanelHtml,/<select[^>]*value="manual"[^>]*aria-label="变频器控制方式"[^>]*disabled[^>]*>/);
 assert.match(rearPanelHtml,/<select[^>]*value="manual"[^>]*aria-label="电磁阀控制方式"[^>]*disabled[^>]*>/);
 assert.match(rearPanelHtml,/<select[^>]*value="manual"[^>]*aria-label="低温棚电动球阀控制方式"[^>]*disabled[^>]*>/);
 assert.match(rearPanelHtml,/<button[^>]*class="primary"[^>]*>中档 35Hz<\/button>/);
 assert.doesNotMatch(rearPanelHtml.match(/<button[^>]*>向后<\/button>/)[0],/disabled/);
 assert.doesNotMatch(rearPanelHtml.match(/<button[^>]*>向前<\/button>/)[0],/disabled/);
 assert.doesNotMatch(rearPanelHtml.match(/<button[^>]*>低档 20Hz<\/button>/)[0],/disabled/);
 assert.doesNotMatch(rearPanelHtml.match(/<button[^>]*aria-label="电磁阀手动开关"[^>]*>/)[0],/disabled/);
 assert.match(rearPanelHtml,/aria-label="低温棚电动球阀开度"/);
 assert.match(rearPanelHtml,/aria-label="变频器实际反馈">35\.0 Hz</);
 assert.match(rearPanelHtml,/<strong>前行程开关<\/strong>[\s\S]*?>连通<\/span>\s*<span class="device-feedback">有车<\/span>/);
 assert.match(rearPanelHtml,/<strong>后行程开关<\/strong>[\s\S]*?>连通<\/span>\s*<span class="device-feedback">无车<\/span>/);
 equipmentList[4].enabled=false;
 const rearPanelOfflineHtml=await render(RearPanel);
 assert.match(rearPanelOfflineHtml,/<strong>后行程开关<\/strong>[\s\S]*?>未连通<\/span>\s*<span class="device-feedback">—<\/span>/);
 assert.ok(rearPanelOfflineHtml.includes('当前已停机'));
 // 4. 低温棚自动养生运行中：清晰展示已运行时长、行走/减速停车/间歇等待剩余倒计时及故障停机上次耗时
 equipmentList[4].enabled=true;
 Object.assign(sheds.rear,{
  running:true, elapsed:195, stageDuration:3600, motionPhase:'travel',
  motionDetail:{phase:'travel',direction:'forward',frequency:50,pass_elapsed:42,max_travel_seconds:180,dwell_seconds:60,dwell_remaining:0},
  taskRecipe:{stages:[{name:'spraying',duration_seconds:3600}],motion:{frequency:50,dwell_seconds:60,max_travel_seconds:180,ball_valve_open:true}},
 });
 const rearAutoTravelHtml=await render(RearPanel);
 assert.ok(rearAutoTravelHtml.includes('向前喷淋行走中 · 已运行 00:03:15 / 01:00:00'));
 assert.ok(rearAutoTravelHtml.includes('自动向前行走 · 50 Hz'));
 assert.ok(rearAutoTravelHtml.includes('行走期间自动开启喷淋'));
 assert.ok(rearAutoTravelHtml.includes('水循环保温自动开启（100%）'));
 Object.assign(sheds.rear,{
  elapsed:260, motionPhase:'dwell',
  motionDetail:{phase:'dwell',direction:'forward',frequency:0,pass_elapsed:0,max_travel_seconds:180,dwell_seconds:60,dwell_remaining:47.2},
 });
 const rearAutoDwellHtml=await render(RearPanel);
 assert.ok(rearAutoDwellHtml.includes('间歇等待中（剩余 00:00:48）· 已运行 00:04:20 / 01:00:00'));
 assert.ok(rearAutoDwellHtml.includes('间歇等待停机（0 Hz）· 剩余 00:00:48 后换向'));
 assert.ok(rearAutoDwellHtml.includes('停车等待期间自动关闭'));
 Object.assign(sheds.rear,{
  running:false, motionPhase:null, motionDetail:null, fault:'output_failure',
  lastTaskSummary:{status:'faulted',elapsed:254,total_seconds:3600,fault_message:'门架单程行走超时未触发行程开关，移动喷淋已停止。'},
 });
 const rearStoppedHtml=await render(RearPanel);
 assert.ok(rearStoppedHtml.includes('故障已停机 · 上次运行 00:04:14'));
 assert.equal(requests,0);
 console.log('实时页：统一页面/隐藏急停与工艺、五设备逐路控制且不改反馈、空关联、运行阶段及断连/维护/远程禁用通过；未发送网络请求。');
}finally{globalThis.fetch=originalFetch;await server.close();}
