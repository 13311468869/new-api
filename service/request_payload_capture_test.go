package service

import (
	"testing"

	"github.com/QuantumNous/new-api/setting/operation_setting"
)

func TestPayloadCaptureEnabledForChannel(t *testing.T) {
	originEnabled := operation_setting.PayloadCaptureEnabled
	originChannels := operation_setting.PayloadCaptureChannels
	t.Cleanup(func() {
		operation_setting.PayloadCaptureEnabled = originEnabled
		operation_setting.PayloadCaptureChannels = originChannels
	})

	operation_setting.PayloadCaptureEnabled = false
	operation_setting.PayloadCaptureChannels = ""
	if PayloadCaptureEnabledForChannel(150) {
		t.Fatal("总开关关闭时任何渠道都不应落库")
	}

	operation_setting.PayloadCaptureEnabled = true
	if !PayloadCaptureEnabledForChannel(150) || !PayloadCaptureEnabledForChannel(0) {
		t.Fatal("白名单为空表示全部渠道")
	}

	operation_setting.PayloadCaptureChannels = "150, 151"
	if !PayloadCaptureEnabledForChannel(150) {
		t.Fatal("白名单内的渠道应落库")
	}
	if PayloadCaptureEnabledForChannel(152) {
		t.Fatal("白名单外的渠道不应落库")
	}
	if PayloadCaptureEnabledForChannel(0) {
		t.Fatal("白名单模式下拉不到渠道时不应落库")
	}
}
