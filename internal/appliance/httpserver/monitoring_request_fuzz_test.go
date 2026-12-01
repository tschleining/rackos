package httpserver

import "testing"

func FuzzMonitoringConfigRequest(f *testing.F) {
	f.Add(
		[]byte(testMonitoringCreatePayload),
		false,
	)

	f.Add(
		[]byte(testMonitoringUpdatePayload(`"1"`)),
		true,
	)

	f.Add([]byte(`{}`), false)
	f.Add([]byte(`null`), false)
	f.Add([]byte(`{"name":"\ud800"}`), false)
	f.Add([]byte(`{"name":null}`), true)
	f.Add([]byte{0xff, 0xfe}, false)

	f.Fuzz(func(
		t *testing.T,
		payload []byte,
		update bool,
	) {
		request, err := parseMonitoringConfigRequest(
			payload,
			update,
		)

		if err != nil {
			if request != (monitoringConfigRequest{}) {
				t.Fatal("rejected input returned partial configuration")
			}

			return
		}

		if len(payload) > maxMonitoringRequestBytes {
			t.Fatal("oversized payload was accepted")
		}

		if err := request.config.Validate(); err != nil {
			t.Fatalf(
				"parser returned invalid configuration: %v",
				err,
			)
		}

		if request.config.Enabled {
			t.Fatal("request parser enabled a monitoring check")
		}

		if update {
			if request.expectedRevision < 1 {
				t.Fatal("replacement has invalid expected revision")
			}
		} else if request.expectedRevision != 0 {
			t.Fatal("creation has an unexpected revision")
		}
	})
}
