import assert from 'node:assert/strict';
import {createServer} from 'vite';
const server=await createServer({server:{middlewareMode:true,hmr:false,watch:null}});
const originalFetch=globalThis.fetch;
try {
 const {sensorAverage}=await server.ssrLoadModule('/src/console/sensorReadings.ts');
 const reading=(temperature,humidity=50,quality='good',stale=false)=>({quality,stale,values:{temperature,humidity}});
 assert.equal(sensorAverage({'front.sensor1':reading(0),'front.sensor2':reading(100)},'front','temperature'),50);
 for(const value of [-1,100.1,6000,NaN,Infinity,null,true,'25']){
  assert.equal(sensorAverage({'front.sensor1':reading(value),'front.sensor2':reading(20)},'front','temperature'),20);
 }
 for(const quality of ['offline','disabled','unavailable','stale','simulated'])assert.equal(sensorAverage({'front.sensor1':reading(90,50,quality)},'front','temperature'),null);
 assert.equal(sensorAverage({'front.sensor1':reading(90,50,'good',true)},'front','temperature'),null);
 assert.equal(sensorAverage({'rear.sensor1':reading(10)},'front','temperature'),null);
 assert.equal(sensorAverage({'rear.sensor1':reading(10)},'rear','temperature'),10);
 const raw={'front.sensor1':reading(20,6000),'front.sensor2':reading(30,70),'front.sensor3':reading(6000,90,'offline'),'front.valve':{quality:'good',values:{opening:30}}};
 const initial=JSON.stringify(raw);
 assert.equal(sensorAverage(raw,'front','temperature'),25);assert.equal(sensorAverage(raw,'front','humidity'),70);
 assert.equal(JSON.stringify(raw),initial);
 const {backend,refreshStatus,isDeviceConnected,numeric,liveSamples}=await server.ssrLoadModule('/src/console/backend.ts');
 const {sampleMetric,shedSensorHistory,historyFor}=await server.ssrLoadModule('/src/console/telemetry.ts');
 const {devices}=await server.ssrLoadModule('/src/console/equipment.ts');
 const {sheds}=await server.ssrLoadModule('/src/console/state.ts');
 const generated={recorded_at:'2026-11-06T00:00:00Z',devices:{'front.sensor1':reading(25,75,'simulated')}};
 assert.equal(numeric(generated.devices['front.sensor1'],'temperature'),null);
 assert.equal(sampleMetric(generated,'front.sensor1','temperature'),null);
 assert.equal(shedSensorHistory('front',[generated])[0].sensors[0].temperature,null);
 devices.push({id:'front.sensor1',kind:'temperature',access:{type:'rs485'}});
 liveSamples.splice(0,liveSamples.length,generated);
 assert.equal(historyFor('front.sensor1','temperature')[0].value,null);
 assert.equal(numeric(reading(0),'temperature'),0,'真实零值仍有效');
 devices.push({id:'front.valve',enabled:true});
 const status={healthy:true,unlocked:true,device:{name:'养护系统',code:'local'},state:{devices:raw,outputs:{},sheds:{front:{mode:'auto',trolley_number:null,task:null},rear:{mode:'auto',task:null}},aggregates:{front:{temperature:6000,humidity:6000}}}};
 globalThis.fetch=async()=>new Response(JSON.stringify(status),{status:200});
 await refreshStatus();
 assert.equal(sheds.front.temperature,25);assert.equal(sheds.front.humidity,70);assert.equal(sheds.rear.temperature,null);
 assert.equal(backend.values['front.sensor1'].values.humidity,6000,'不能回写原始响应');
 assert.equal(isDeviceConnected('front.valve'),true);assert.equal(isDeviceConnected('missing'),false);
 backend.values['front.valve'].stale=true;assert.equal(isDeviceConnected('front.valve'),false);
 backend.values['front.valve'].stale=false;assert.equal(isDeviceConnected('front.valve'),true);
 backend.values['front.valve'].quality='simulated';assert.equal(isDeviceConnected('front.valve'),false);
 backend.values['front.valve'].quality='good';devices.find(d=>d.id==='front.valve').enabled=false;assert.equal(isDeviceConnected('front.valve'),false);
 devices.find(d=>d.id==='front.valve').enabled=true;backend.connected=false;assert.equal(isDeviceConnected('front.valve'),false);
 status.healthy=false;await refreshStatus();assert.equal(sheds.front.temperature,null);assert.equal(sheds.front.humidity,null);
 assert.equal(JSON.stringify(raw),initial);
 console.log('实时平均：两棚独立、0–100边界、逐指标过滤、离线/过期/异常剔除、无值为null及源数据不回写；连接状态不伪造通过。');
} finally {globalThis.fetch=originalFetch;await server.close();}
