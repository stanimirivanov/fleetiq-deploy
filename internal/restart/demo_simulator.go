package restart

// simulatorFiles is the single-device input pair mounted at /run/demo.
// Keep the original compact JSON encoding, field order and trailing LF.
type simulatorFiles struct {
	config, identities []byte
}

// Use a fixed synthetic seed and record time for offline review only.
// A live seed would require its own retained identity and timestamp.
func offlineSimulatorFiles() simulatorFiles {
	const device = "demo-device"
	const imei = "100000000000009"
	const timestampMs = "1700000000000"
	return simulatorFiles{
		config: []byte(`{"schemaVersion":1,"identityFile":"identities.json","deviceId":"` + device + `",` +
			`"target":{"transport":"tcp","host":"tcp-ingestion","port":55027},` +
			`"retry":{"maxAttempts":2,"ackDeadlineMs":3000,"totalDeadlineMs":10000},` +
			`"record":{"schemaVersion":1,"timestampMs":"` + timestampMs + `","priority":0,` +
			`"longitudeE7":233000000,"latitudeE7":427000000,"altitude":0,"angle":0,` +
			`"satellites":8,"speed":0,"eventId":0,"io":[]}}` + "\n"),
		identities: []byte(`{"` + device + `":"` + imei + `"}` + "\n"),
	}
}

// Only the exact reviewed pair in internal/cli/testdata is admissible.
// Check each file independently before returning either preview field.
func (f simulatorFiles) reviewedHashes() (config, identities string, err error) {
	config, identities = sum(f.config), sum(f.identities)
	if config != "2714696c67e6ad172246348294465cdd76451435f34b5081021ad1099c0a5f7b" ||
		identities != "b7028e2358409fb937322d8f89c780079683f1501456315a03a12f2d1bf332da" {
		return "", "", demoRefused
	}
	return config, identities, nil
}
