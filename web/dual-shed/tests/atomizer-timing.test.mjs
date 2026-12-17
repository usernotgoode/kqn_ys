import assert from 'node:assert/strict';
import {createServer} from 'vite';
const legacyKey='curing-ui-front-recipe-v2';
const key='curing-ui-front-recipe-v3';
const values=new Map([[legacyKey,JSON.stringify({hours:[4,16,4],maximumTemperature:50,maxCoolingPerHour:10,humidityLower:90})]]);
const previousStorage=globalThis.localStorage;let fail=false;
globalThis.localStorage={getItem:k=>values.get(k)??null,setItem:(k,v)=>{if(fail)throw new Error('unavailable');values.set(k,v);}};
let server=await createServer({server:{middlewareMode:true,hmr:false,watch:null}});
try {
 const recipe=await server.ssrLoadModule('/src/console/recipes.ts');
 const {autoRecipe,atomizerTimings,atomizerTimingError,frontRecipePayload,saveRecipe}=recipe;
 const defaults={a:{runMinutes:5,stopMinutes:5},b:{runMinutes:5,stopMinutes:5},spray:{runMinutes:5,stopMinutes:5}};
 assert.deepEqual(JSON.parse(JSON.stringify(atomizerTimings)),defaults,'旧配置缺少时序时按5/5补齐');
 const timing={a:{runMinutes:3,stopMinutes:5},b:{runMinutes:2,stopMinutes:4},spray:{runMinutes:1,stopMinutes:6}};
 assert.equal(saveRecipe(autoRecipe,{lower:90},10,timing),'');
 assert.equal(atomizerTimings.a.runMinutes,3);assert.equal(atomizerTimings.b.runMinutes,2);assert.equal(atomizerTimings.spray.runMinutes,1);
 assert.deepEqual(JSON.parse(values.get(key)).atomizers,timing);
 assert.deepEqual(frontRecipePayload().atomizers,timing,'启动配方记录本轮自动时序');
 for(const value of [0,-1,NaN,Infinity,'3','']){
  assert.ok(atomizerTimingError({a:{runMinutes:value,stopMinutes:5},b:{runMinutes:2,stopMinutes:4},spray:{runMinutes:1,stopMinutes:6}}));
  assert.ok(atomizerTimingError({a:{runMinutes:3,stopMinutes:5},b:{runMinutes:2,stopMinutes:4},spray:{runMinutes:value,stopMinutes:6}}));
 }
 assert.ok(atomizerTimingError({a:{runMinutes:'',stopMinutes:''},b:defaults.b,spray:defaults.spray}));
 const saved=values.get(key), current=JSON.stringify(atomizerTimings);fail=true;
 assert.match(saveRecipe(autoRecipe,{lower:91},10,{a:{runMinutes:6,stopMinutes:7},b:{runMinutes:8,stopMinutes:9},spray:{runMinutes:2,stopMinutes:3}}),/存储/);
 assert.equal(values.get(key),saved);assert.equal(JSON.stringify(atomizerTimings),current);assert.equal(recipe.humidityLimits.lower,90);
 fail=false;await server.close();server=await createServer({server:{middlewareMode:true,hmr:false,watch:null}});
 const reloaded=await server.ssrLoadModule('/src/console/recipes.ts');
 assert.equal(reloaded.atomizerTimings.a.runMinutes,3);assert.equal(reloaded.atomizerTimings.b.stopMinutes,4);assert.equal(reloaded.atomizerTimings.spray.stopMinutes,6);
 console.log('加湿与喷淋时序：A/B/喷淋独立、默认5/5、正数校验、旧配置、持久化与任务参数通过。');
} finally {globalThis.localStorage=previousStorage;await server.close();}
