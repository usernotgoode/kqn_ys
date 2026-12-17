import type { SerialPort } from "@ihmeng/touch-ui/logic/serialPorts";
import { reactive } from "vue";
import { preferences } from "./state";
import { applyTankSettings, controlDrafts, type TankSettings } from "./tankState";
export interface IoChannels {input:number[];output:number[]}
export interface RelayDriver {id:string;label:string;channels:IoChannels;baudrate?:number;baudrates?:number[];bytesize?:number;parity?:string;stopbits?:number}
export interface Metric {key:string;label:string;unit:string|null}
export interface Device {id:string;name:string;kind:string;protocol?:string;protocol_id?:string;protocol_label:string;protocol_options?:Record<string,string>;enabled:boolean;address:number|null;access:{type:string;bus?:string;module?:string;channel?:number|null};io_channels?:IoChannels;metrics:Metric[]}
export interface Reading {quality:string;stale?:boolean;values:Record<string,number|boolean|null>}
export interface DeviceIdentity {name:string;code:string;lock_screen_name:string;revision:string;code_editable:boolean}
export const serialPorts = reactive<SerialPort[]>([]);
export const relayDrivers = reactive<RelayDriver[]>([
 {id:"pqw_8do_rtu",label:"品全微8路输出继电器",channels:{input:[],output:[1,2,3,4,5,6,7,8]},baudrate:9600,bytesize:8,parity:"N",stopbits:1},
 {id:"zhongsheng_4di4do_rtu",label:"中盛4路输入4路输出继电器",channels:{input:[1,2,3,4],output:[1,2,3,4]},baudrate:9600,bytesize:8,parity:"N",stopbits:1},
 {id:"zhongsheng_8di8do_rtu",label:"中盛8路输入8路输出继电器",channels:{input:[1,2,3,4,5,6,7,8],output:[1,2,3,4,5,6,7,8]},baudrate:38400,baudrates:[38400,9600],bytesize:8,parity:"N",stopbits:1},
]);
export const devices=reactive<Device[]>([]);
export const backend=reactive({connected:false,healthy:false,unlocked:false,csrf:"",version:"—",softwareName:"空气能控制系统",catalogVersion:0,revision:0,relayReadAvailable:false,acquisitionIntervalSeconds:60,deviceName:"空气能控制系统",deviceCode:"",lockScreenName:"艾环梦空气能控制系统",values:{} as Record<string,Reading>,writableOutputs:[] as string[]});
export class ApiError extends Error { constructor(message:string, public status:number, public confirmationRequired=false) { super(message); } }
export const messageOf=(e:unknown)=>e instanceof Error&&/[\u3400-\u9fff]/.test(e.message)?e.message:"服务连接异常，请稍后重试";
function requestSignal(timeoutMs:number, signal?:AbortSignal):AbortSignal{
 const timeout=AbortSignal.timeout(timeoutMs);
 return signal&&typeof AbortSignal.any==="function"?AbortSignal.any([timeout,signal]):(signal??timeout);
}
export async function api<T=any>(path:string,method="GET",body?:unknown,signal?:AbortSignal):Promise<T>{
 const response=await fetch(`/api/${path}`,{method,credentials:"same-origin",cache:"no-store",signal:requestSignal(8000,signal),headers:{"Content-Type":"application/json",...(method!=="GET"?{"X-CSRFToken":backend.csrf}:{})},...(body===undefined?{}:{body:JSON.stringify(body)})});
 const data=await response.json();if(!response.ok)throw new ApiError(data.message||data.detail||(Array.isArray(data)?data[0]:"请求失败，请重试"), response.status, data.confirmation_required===true);return data;
}
export function applyDeviceIdentity(identity:DeviceIdentity){ backend.deviceName=identity.name;backend.deviceCode=identity.code;backend.lockScreenName=identity.lock_screen_name;document.title=identity.name; }
export async function loadEquipment() {
 const equipment = await api<{devices: Device[]; serial_ports: SerialPort[]; relay_drivers?: RelayDriver[]; relay_read_available: boolean; revision: number}>("equipment");
 if (equipment.revision < backend.revision) return;
 if (equipment.relay_drivers?.length) relayDrivers.splice(0, relayDrivers.length, ...equipment.relay_drivers);
 devices.splice(0, devices.length, ...equipment.devices);
 serialPorts.splice(0, serialPorts.length, ...equipment.serial_ports);
 backend.revision = equipment.revision;
 backend.relayReadAvailable = equipment.relay_read_available;
}
let lastStatusSeq: number | undefined;
let authEpoch = 0;
let authPending = 0;
let pollAbort: AbortController | null = null;
let scheduleImmediatePoll: (() => void) | null = null;
export async function refreshStatus(sinceSeq?: number, signal?: AbortSignal){
 const epoch = authEpoch;
 try {const path = sinceSeq !== undefined ? `status?since_seq=${sinceSeq}&wait=1.5` : "status";const data=await api(path,"GET",undefined,signal);if(typeof data.seq==="number"&&epoch===authEpoch)lastStatusSeq=data.seq;applyDeviceIdentity(data.identity);Object.assign(backend,{connected:true,healthy:data.healthy,...(epoch===authEpoch&&authPending===0?{unlocked:data.unlocked,csrf:data.csrf_token}:{}),version:data.version,softwareName:data.software_name,acquisitionIntervalSeconds:typeof data.acquisition_interval_seconds==="number"?data.acquisition_interval_seconds:backend.acquisitionIntervalSeconds,values:data.devices,writableOutputs:data.writable_outputs||[]});for(const row of data.tanks||[])applyTankSettings(row as TankSettings);for(const [id,value] of Object.entries(data.manual_intents||{})){if(controlDrafts[id])controlDrafts[id]!.enabled=value===true;}if(!devices.length || backend.catalogVersion!==data.catalog_version || backend.revision!==data.configuration_revision){await loadEquipment();backend.catalogVersion=data.catalog_version;}}
 catch(e){if(signal?.aborted)throw e;lastStatusSeq=undefined;Object.assign(backend,{connected:false,healthy:false,values:{},writableOutputs:[]});throw e;}
}
export async function login(password:string){
 ++authPending;++authEpoch;pollAbort?.abort();
 try {
  if (!backend.csrf) { const s=await api("status"); backend.csrf=s.csrf_token; }
  let data;
  try { data=await api("access","POST",{password}); }
  catch (error) {
   if (!(error instanceof Error && /令牌|CSRF/i.test(error.message))) throw error;
   const s=await api("status"); backend.csrf=s.csrf_token;
   data=await api("access","POST",{password});
  }
  ++authEpoch;lastStatusSeq=undefined;backend.csrf=data.csrf_token;backend.unlocked=true;
 }
 finally {--authPending;}
 scheduleImmediatePoll?.();
}
export async function logout(){
 ++authPending;++authEpoch;pollAbort?.abort();lastStatusSeq=undefined;backend.unlocked=false;
 try {await api("access","DELETE");} finally {--authPending;}
}
export function startBackend() {
 let stopped = false, timer: ReturnType<typeof setTimeout> | undefined;
 const poll = async () => {
  if (stopped) return;
  if (authPending > 0) { timer = setTimeout(poll, 100); return; }
  let ok = false;
  const controller = new AbortController();
  pollAbort = controller;
  try {
   const useLongPoll = backend.unlocked && preferences.refreshSeconds <= 1;
   await refreshStatus(useLongPoll ? lastStatusSeq : undefined, controller.signal);
   ok = true;
  } catch {} finally {
   if (pollAbort === controller) pollAbort = null;
  }
  if (!stopped) {
   const delay = controller.signal.aborted ? 100 : (!backend.unlocked ? 1500 : (preferences.refreshSeconds <= 1 ? (ok ? 50 : 1000) : preferences.refreshSeconds * 1000));
   timer = setTimeout(poll, delay);
  }
 };
 scheduleImmediatePoll = () => { if (!stopped) { if (timer !== undefined) clearTimeout(timer); void poll(); } };
 void poll();
 return () => { stopped = true; scheduleImmediatePoll = null; pollAbort?.abort(); clearTimeout(timer); };
}
export function readingValue(device:Device,metric:Metric,values=backend.values){const reading=values[device.id];const value=reading?.values[metric.key];if(reading?.quality!=="good"||reading.stale||value==null)return "—";if(typeof value==="boolean")return value?"开":"关";if(!Number.isFinite(value))return "—";const digits=metric.unit==="kWh"||metric.unit==="kW"?2:1;return value.toFixed(digits);}
export function isDeviceConnected(id: string) {
 const device = devices.find(row => row.id === id), reading = backend.values[id];
 return backend.connected && backend.healthy && device?.enabled === true
  && reading?.quality === "good" && !reading.stale;
}
export function deviceStatus(device:Device){return isDeviceConnected(device.id)?"连通":"未连通";}
export function connection(device:Device){return device.access.type==="electrical"?`继电器输出 ${device.access.channel ?? "—"}`:`地址 ${device.address ?? "—"}`;}
