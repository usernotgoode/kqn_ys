package dual

import "testing"

func TestDualDeviceIdentityInitAndEditPersistence(t *testing.T) {
	origName, origCode := DefaultDeviceName, DefaultDeviceCode
	defer func() {
		DefaultDeviceName, DefaultDeviceCode = origName, origCode
	}()

	DefaultDeviceName = "三号养生棚"
	DefaultDeviceCode = "curing-003"
	dir := t.TempDir()

	rec, rev, err := ReadDualDeviceFile(dir)
	if err != nil {
		t.Fatalf("ReadDualDeviceFile init err=%v", err)
	}
	if rec.DeviceName != "三号养生棚" || rec.DeviceCode != "curing-003" || rec.LockScreenName != "艾环梦" {
		t.Fatalf("首次初始化默认身份不符预期: %+v", rec)
	}

	// 手动改回“艾环梦”或任意自定义名称后，后续读取绝不能回弹覆写
	customLock := "艾环梦"
	saved, rev2, status, err := SaveDualIdentity(dir, "艾环梦", "curing-003", &customLock, rev)
	if err != nil || status != 200 {
		t.Fatalf("SaveDualIdentity err=%v status=%d", err, status)
	}
	if saved.DeviceName != "艾环梦" || saved.LockScreenName != "艾环梦" {
		t.Fatalf("保存后返回不符: %+v", saved)
	}

	reloaded, rev3, err := ReadDualDeviceFile(dir)
	if err != nil {
		t.Fatalf("ReadDualDeviceFile reload err=%v", err)
	}
	if reloaded.DeviceName != "艾环梦" || reloaded.DeviceCode != "curing-003" || reloaded.LockScreenName != "艾环梦" {
		t.Fatalf("重新读取后出现回弹覆写: %+v", reloaded)
	}
	if rev3 != rev2 {
		t.Fatalf("未修改时 revision 不应变化: got=%s want=%s", rev3, rev2)
	}

	// 锁屏名称改为自定义后再改回“艾环梦”也必须稳定持久
	lockA := "三号棚锁屏"
	_, rev4, status, err := SaveDualIdentity(dir, "三号养生棚", "curing-003", &lockA, rev3)
	if err != nil || status != 200 {
		t.Fatalf("SaveDualIdentity(lockA) err=%v status=%d", err, status)
	}
	lockB := "艾环梦"
	_, _, status, err = SaveDualIdentity(dir, "三号养生棚", "curing-003", &lockB, rev4)
	if err != nil || status != 200 {
		t.Fatalf("SaveDualIdentity(lockB) err=%v status=%d", err, status)
	}
	finalRec, _, err := ReadDualDeviceFile(dir)
	if err != nil {
		t.Fatalf("ReadDualDeviceFile final err=%v", err)
	}
	if finalRec.DeviceName != "三号养生棚" || finalRec.LockScreenName != "艾环梦" {
		t.Fatalf("最终持久化结果不符: %+v", finalRec)
	}
}

func TestApplyAdjustmentRawFilterAndClamp(t *testing.T) {
	adj := MetricAdjustment{Mode: "factor", Value: 1.5}
	// 原始值超界（200°C / -25°C / 120%RH）必须丢弃返回 nil，绝不伪造钳制
	wildHighT := 200.0
	if got := ApplyAdjustmentDigits(&wildHighT, adj, false, 3); got != nil {
		t.Fatalf("expected nil for wild high temp 200, got %v", *got)
	}
	wildLowT := -25.0
	if got := ApplyAdjustmentDigits(&wildLowT, adj, false, 3); got != nil {
		t.Fatalf("expected nil for wild low temp -25, got %v", *got)
	}
	wildH := 120.0
	if got := ApplyAdjustmentDigits(&wildH, adj, true, 3); got != nil {
		t.Fatalf("expected nil for wild humidity 120, got %v", *got)
	}
	// 合法原始值 45°C * 1.5 = 67.5 -> 钳制为 55.0°C
	validT := 45.0
	gotT := ApplyAdjustmentDigits(&validT, adj, false, 3)
	if gotT == nil || *gotT != 55.0 {
		t.Fatalf("expected clamped 55.0, got %v", gotT)
	}
	// 合法负温 -15°C * 1.5 = -22.5 -> 钳制为 -20.0°C
	negT := -15.0
	gotNeg := ApplyAdjustmentDigits(&negT, adj, false, 3)
	if gotNeg == nil || *gotNeg != -20.0 {
		t.Fatalf("expected clamped -20.0, got %v", gotNeg)
	}
}
