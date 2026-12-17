<script setup lang="ts">
import { computed, ref, watch } from "vue";
import AirOutputControl from "../components/AirOutputControl.vue";
import AirPumpControl from "../components/AirPumpControl.vue";
import AppIcon from "@ihmeng/touch-ui/components/AppIcon.vue";
import TouchDialog from "@ihmeng/touch-ui/components/TouchDialog.vue";
import { api, ApiError, backend, isDeviceConnected, messageOf } from "../console/backend";
import EquipmentPassword from "@ihmeng/touch-ui/components/EquipmentPassword.vue";
import { applyTankSettings, tankSettings, type TankSettings } from "../console/tankState";
import {
  tanks, purifier, outputFeedback, sensorNumber, waterLevel, waterLevelState, transmitterReading,
  validateRefillSettings, type RefillSettings,
} from "../console/airControls";

type Tank = typeof tanks[number];
const readings = computed(() => tanks.map((tank, index) => {
  const levelValue = waterLevel(tank.pressure);
  const cfg = tankSettings[index + 1];
  const lowLevel = cfg?.low ?? 0.2;
  const midLevel = cfg?.mid ?? 1.0;
  const highLevel = cfg?.high ?? 1.5;
  return {
    ...tank,
    temperatureValue: sensorNumber(tank.temperature, "temperature"),
    levelValue,
    meterReading: transmitterReading(tank.pressure),
    levelState: waterLevelState(levelValue, lowLevel, midLevel, highLevel),
  };
}));

const tank1Level = computed(() => readings.value[0]?.levelValue ?? null);
const tank1LowLevel = computed(() => tankSettings[1]?.low ?? 0.2);

const pumps = [
  { tankId: 1 as const, output: { id: "cabinet.pump1", name: "热源循环泵", label: "热源循环泵" } },
  { tankId: 3 as const, output: { id: "cabinet.hotPump1", name: "热水循环泵", label: "热水循环泵" } },
];

const purifierConnected = computed(() => isDeviceConnected(purifier.id));
const purifierFeedback = computed(() => outputFeedback(purifier.id));

const available = computed(() => backend.connected && backend.healthy && backend.unlocked);
const editing = ref<Tank | null>(null);
const draft = ref<RefillSettings>({ low: 0.2, mid: 1.0, high: 1.5, delay_minutes: 2 });
const passwordTank = ref<Tank | null>(null), busy = ref(false), passwordError = ref("");
let confirmation = "", revision = 0, preserveDraft = false;
const error = ref("");
const readingText = (value: number | null, decimals = 1) => value === null ? "0.0" : value.toFixed(decimals);

watch(() => backend.unlocked, unlocked => { if (!unlocked) { editing.value = passwordTank.value = null; confirmation = ""; } });
function tankNumber(tank: Tank) { return tanks.findIndex(row => row.valve === tank.valve) + 1; }
function openSettings(tank: Tank) {
  passwordError.value = error.value = "";
  preserveDraft = false;
  void unlockTank(tank);
}
async function unlockTank(tank: Tank, password?: string) {
  if (!available.value || busy.value) return;
  const tankId = tankNumber(tank);
  busy.value = true; passwordError.value = "";
  try {
    const body = password === undefined ? {} : { password };
    const data = await api<{ settings: TankSettings; confirmation: string }>(`tanks/${tankId}/settings-access`, "POST", body);
    if (!backend.unlocked) return;
    applyTankSettings(data.settings);
    if (!preserveDraft) {
      draft.value = {
        low: data.settings.low ?? 0.2,
        mid: data.settings.mid ?? data.settings.start ?? 1.0,
        high: data.settings.high ?? data.settings.stop ?? 1.5,
        delay_minutes: data.settings.delay_minutes ?? 2,
      };
    }
    confirmation = data.confirmation; revision = data.settings.revision;
    error.value = ""; editing.value = tank; passwordTank.value = null;
  } catch (e) {
    if (e instanceof ApiError && e.confirmationRequired && password === undefined) {
      passwordTank.value = tank;
    } else {
      passwordError.value = messageOf(e);
      if (password === undefined) passwordTank.value = tank;
    }
  }
  finally { busy.value = false; }
}
async function confirmPassword(password: string) {
  if (passwordTank.value) await unlockTank(passwordTank.value, password);
}
async function saveSettings() {
  if (!editing.value || !available.value || busy.value) return;
  error.value = validateRefillSettings(draft.value);
  if (error.value) return;
  const tankId = tankNumber(editing.value);
  busy.value = true;
  try {
    const row = await api<TankSettings>(`tanks/${tankId}/settings`, "PUT", { ...draft.value, revision, confirmation });
    applyTankSettings(row); editing.value = null; confirmation = "";
  } catch (e) {
    error.value = messageOf(e);
    if (e instanceof ApiError && e.confirmationRequired) {
      preserveDraft = true; passwordError.value = error.value; passwordTank.value = editing.value;
    }
  } finally { busy.value = false; }
}
function closeSettings() { if (!busy.value) { editing.value = null; confirmation = ""; } }
</script>

<template>
  <div class="screen-page air-realtime">
    <div class="air-console-panel">
      <div class="air-live-band" role="group" aria-label="三水箱实时监测">
        <section
          v-for="tank in readings"
          :key="tank.name"
          class="air-tank-cell"
          :class="{ 'air-tank-low': tank.levelState === '低水位', 'air-tank-fault': tank.levelValue === null && !tank.meterReading }"
          :aria-label="tank.name"
        >
          <div class="air-tank-heading">
            <div class="air-tank-title-group">
              <h2>{{ tank.name }}</h2>
              <span v-if="tank.levelState || tank.meterReading" class="air-level-state" :data-level-state="tank.levelState">
                {{ tank.levelState || ("仪表 " + tank.meterReading) }}
              </span>
            </div>
            <button
              type="button"
              class="secondary air-tank-settings"
              :aria-label="tank.name + '补水设置'"
              :title="tank.name + '补水设置'"
              aria-haspopup="dialog"
              :disabled="!available || busy"
              @click="openSettings(tank)"
            ><AppIcon name="gear" /><span>水位设置</span></button>
          </div>
          <div class="air-tank-metrics">
            <div class="air-metric-item">
              <div class="air-metric-label"><span>温度</span><small>°C</small></div>
              <p class="air-temperature" :aria-label="tank.name + '温度'">
                <i class="air-reading-dot" :class="{ offline: tank.temperatureValue === null }" role="img" :aria-label="tank.name + (tank.temperatureValue === null ? '温度异常' : '温度连通')" />
                <b>{{ readingText(tank.temperatureValue) }}</b>
              </p>
            </div>
            <div class="air-metric-item">
              <div class="air-metric-label"><span>水位</span><small>m</small></div>
              <p class="air-water-level" :aria-label="tank.name + '液位水位'">
                <i class="air-reading-dot" :class="{ offline: tank.levelValue === null }" role="img" :aria-label="tank.name + (tank.levelValue === null ? '水位异常' : '水位连通')" />
                <b>{{ tank.levelValue === null && tank.meterReading ? "—" : readingText(tank.levelValue, 2) }}</b>
              </p>
            </div>
          </div>
        </section>
      </div>

      <div class="air-control-section" role="group" aria-label="设备控制">
        <div class="air-control-columns" aria-hidden="true">
          <span>设备</span>
          <span>连接状态</span>
          <span>实际反馈</span>
          <span>控制方式</span>
          <span>设备操作</span>
        </div>

        <AirOutputControl
          v-for="tank in readings"
          :key="tank.valve"
          :output="{ id: tank.valve, name: tank.name + '补水阀', label: tank.name + '补水阀' }"
        />

        <AirPumpControl
          v-for="pump in pumps"
          :key="pump.output.id"
          :tank-id="pump.tankId"
          :output="pump.output"
          :tank1-level="tank1Level"
          :tank1-low-level="tank1LowLevel"
        />

        <div class="air-control-row air-readonly-row">
          <strong class="air-control-name">{{ purifier.label }}</strong>
          <div>
            <span class="connection" :class="{ offline: !purifierConnected }">{{ purifierConnected ? "连通" : "未连通" }}</span>
          </div>
          <span
            class="air-feedback-text"
            :data-on="purifierFeedback === '开' ? 'true' : purifierFeedback === '关' ? 'false' : 'unknown'"
            aria-label="净水器实际反馈"
          >{{ purifierFeedback }}</span>
          <div>
            <span class="air-mode-note" data-state="sync">联动 3号补水阀</span>
          </div>
          <div class="air-action-cell">
            <span class="air-readonly-dash" aria-hidden="true">—</span>
          </div>
        </div>
      </div>
    </div>

    <EquipmentPassword v-if="passwordTank" :busy="busy" :error="passwordError" confirm-label="确认" busy-label="正在确认…" @confirm="confirmPassword" @change="passwordError = ''" @close="passwordTank = null" />
    <TouchDialog v-else-if="editing" title-id="tank-refill-title" @close="closeSettings">
      <form class="modal air-refill-settings" @submit.prevent="saveSettings">
        <div class="section-heading"><h2 id="tank-refill-title">{{ editing.name }}水位设置</h2><button type="button" class="icon-button" aria-label="关闭水位设置" @click="closeSettings" :disabled="busy"><AppIcon name="close" /></button></div>
        <div class="air-refill-grid">
          <label class="field">低水位（米）<input v-model.number="draft.low" type="number" min="0" max="2" step="any" required aria-label="低水位" :disabled="!available || busy" /></label>
          <label class="field">中水位（米）<input v-model.number="draft.mid" type="number" min="0" max="2" step="any" required aria-label="中水位" :disabled="!available || busy" /></label>
          <label class="field">高水位（米）<input v-model.number="draft.high" type="number" min="0" max="2" step="any" required aria-label="高水位" :disabled="!available || busy" /></label>
          <label class="field">持续确认时间（分钟）<input v-model.number="draft.delay_minutes" type="number" min="1" max="1440" step="1" required aria-label="持续确认时间" :disabled="!available || busy" /></label>
        </div>
        <p v-if="error" class="form-error" role="alert">{{ error }}</p>
        <div class="dialog-actions"><button type="button" class="secondary" @click="closeSettings" :disabled="busy">取消</button><button class="primary" :disabled="!available || busy">确定</button></div>
      </form>
    </TouchDialog>
  </div>
</template>
