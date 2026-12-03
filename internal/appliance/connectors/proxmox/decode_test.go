package proxmox

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/connectors"
)

// Synthetic fixture representing the initial
// supported Proxmox resource types.
const testClusterResourcesJSON = `{
	"data": [
		{
			"id": "node/pve01",
			"type": "node",
			"node": "pve01",
			"status": "online",
			"cpu": 0.25,
			"maxcpu": 8,
			"mem": 4294967296,
			"maxmem": 17179869184,
			"disk": 10737418240,
			"maxdisk": 107374182400,
			"uptime": 86400
		},
		{
			"id": "qemu/100",
			"type": "qemu",
			"vmid": 100,
			"node": "pve01",
			"name": "web-server",
			"status": "running",
			"cpu": 0.125,
			"maxcpu": 4,
			"mem": "2147483648",
			"maxmem": 4294967296,
			"disk": 0,
			"maxdisk": 34359738368,
			"uptime": 3600
		},
		{
			"id": "lxc/101",
			"type": "lxc",
			"vmid": 101,
			"node": "pve01",
			"name": "dns-server",
			"status": "stopped",
			"cpu": 0,
			"maxcpu": 2,
			"mem": 0,
			"maxmem": 1073741824,
			"uptime": 0
		},
		{
			"id": "storage/pve01/local-lvm",
			"type": "storage",
			"node": "pve01",
			"storage": "local-lvm",
			"status": "available",
			"disk": "53687091200",
			"maxdisk": "214748364800",
			"shared": 0
		},
		{
			"id": "/pool/lab",
			"type": "pool",
			"pool": "lab"
		},
		{
			"id": "sdn/pve01/localnetwork",
			"type": "sdn",
			"status": "ok"
		}
	]
}`

func requireResourceJSON(
	t *testing.T,
	row string,
) ClusterResource {
	t.Helper()

	result, err := decodeClusterResources(
		context.Background(),
		[]byte(`{"data":[`+row+`]}`),
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(result.Resources) != 1 {
		t.Fatal("incorrect resource count")
	}

	return result.Resources[0]
}

func requireMeasurement[T comparable](
	t *testing.T,
	value *T,
	expected T,
) {
	t.Helper()

	if value == nil || *value != expected {
		t.Fatal("incorrect decoded measurement")
	}
}

func TestDecodeVersion(t *testing.T) {
	result, err := decodeVersion(
		[]byte(`{
			"data": {
				"version": "9.0.1",
				"release": "9.0",
				"repoid": "abcdef0123456789",
				"console": "xtermjs"
			}
		}`),
	)

	if err != nil {
		t.Fatal(err)
	}

	expected := VersionInfo{
		Version: "9.0.1",
		Release: "9.0",
		RepoID:  "abcdef0123456789",
	}

	if result != expected {
		t.Fatal("incorrect decoded version")
	}
}

func TestDecodeVersionOptionalFields(t *testing.T) {
	result, err := decodeVersion(
		[]byte(`{"data":{"version":"9.0.1"}}`),
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Version != "9.0.1" ||
		result.Release != "" ||
		result.RepoID != "" {
		t.Fatal("incorrect optional version fields")
	}
}

func TestDecodeVersionRejectsInvalidData(t *testing.T) {
	tests := []string{
		"",
		"null",
		"[]",
		"{}",
		`{"data":null}`,
		`{"data":[]}`,
		`{"data":{}}`,
		`{"data":{"version":null}}`,
		`{"data":{"version":""}}`,
		`{"data":{"version":9}}`,
		`{"data":{"version":" 9.0"}}`,
		`{"data":{"version":"9.0\n"}}`,
		`{"data":{"version":"9.0","release":9}}`,
		`{"data":{"version":"9.0","repoid":false}}`,
		`{"data":{"version":"9.0","version":"8.0"}}`,
		`{"data":{"version":"9.0"}}{}`,
		`{"data":{"version":"9.0"},"errors":{"failure":"synthetic"}}`,
		`{"Data":{"version":"9.0"}}`,
	}

	for index, body := range tests {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			result, err := decodeVersion([]byte(body))

			if result != (VersionInfo{}) ||
				!errors.Is(err, ErrInvalidResponse) {
				t.Fatal("invalid version response accepted")
			}
		})
	}
}

func TestDecodeClusterResources(t *testing.T) {
	result, err := decodeClusterResources(
		context.Background(),
		[]byte(testClusterResourcesJSON),
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(result.Resources) != 4 ||
		result.UnsupportedResourceCount != 2 {
		t.Fatal("incorrect supported resource counts")
	}

	node := result.Resources[0]

	if node.Type != ResourceTypeNode ||
		node.ID != "node/pve01" ||
		node.Status != "online" {
		t.Fatal("incorrect node representation")
	}

	requireMeasurement(t, node.CPU, 0.25)
	requireMeasurement(t, node.MaxCPU, 8.0)
	requireMeasurement(t, node.MemoryBytes, int64(4294967296))
	requireMeasurement(t, node.UptimeSeconds, int64(86400))

	vm := result.Resources[1]

	if vm.Type != ResourceTypeQEMU ||
		vm.Name != "web-server" ||
		vm.Node != "pve01" {
		t.Fatal("incorrect virtual machine representation")
	}

	requireMeasurement(t, vm.VMID, int64(100))
	requireMeasurement(t, vm.MemoryBytes, int64(2147483648))
	requireMeasurement(t, vm.DiskBytes, int64(0))

	container := result.Resources[2]

	if container.Type != ResourceTypeLXC ||
		container.Status != "stopped" {
		t.Fatal("incorrect container representation")
	}

	requireMeasurement(t, container.VMID, int64(101))
	requireMeasurement(t, container.CPU, 0.0)
	requireMeasurement(t, container.MemoryBytes, int64(0))
	requireMeasurement(t, container.UptimeSeconds, int64(0))

	if container.DiskBytes != nil {
		t.Fatal("missing measurement became zero")
	}

	storage := result.Resources[3]

	if storage.Type != ResourceTypeStorage ||
		storage.Storage != "local-lvm" {
		t.Fatal("incorrect storage representation")
	}

	requireMeasurement(t, storage.Shared, false)
	requireMeasurement(t, storage.DiskBytes, int64(53687091200))
	requireMeasurement(t, storage.MaxDiskBytes, int64(214748364800))
}

func TestDecodeClusterResourcesEmpty(t *testing.T) {
	result, err := decodeClusterResources(
		context.Background(),
		[]byte(`{"data":[]}`),
	)

	if err != nil ||
		result.Resources == nil ||
		len(result.Resources) != 0 ||
		result.UnsupportedResourceCount != 0 {
		t.Fatal("empty observation incorrectly decoded")
	}
}

func TestDecodeClusterResourcesUnsupportedKinds(t *testing.T) {
	result, err := decodeClusterResources(
		context.Background(),
		[]byte(`{
			"data": [
				{"id":"/pool/lab","type":"pool"},
				{"id":"sdn/pve/zone","type":"sdn"},
				{"id":"future/one","type":"future-resource"}
			]
		}`),
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Resources == nil ||
		len(result.Resources) != 0 ||
		result.UnsupportedResourceCount != 3 {
		t.Fatal("unsupported resource handling failed")
	}
}

func TestDecodeClusterResourceOptionalMeasurements(t *testing.T) {
	resource := requireResourceJSON(
		t,
		`{
			"id":"qemu/100",
			"type":"qemu",
			"vmid":100,
			"status":"unknown",
			"cpu":null,
			"mem":null,
			"uptime":null
		}`,
	)

	if resource.CPU != nil ||
		resource.MaxCPU != nil ||
		resource.MemoryBytes != nil ||
		resource.MaxMemoryBytes != nil ||
		resource.DiskBytes != nil ||
		resource.MaxDiskBytes != nil ||
		resource.UptimeSeconds != nil ||
		resource.Shared != nil {
		t.Fatal("missing measurement was fabricated")
	}
}

func TestDecodeClusterResourceExactIntegerPrecision(t *testing.T) {
	resource := requireResourceJSON(
		t,
		`{
			"id":"node/pve01",
			"type":"node",
			"mem":9007199254740993,
			"maxmem":"9223372036854775807",
			"disk":0,
			"maxdisk":"0"
		}`,
	)

	requireMeasurement(
		t,
		resource.MemoryBytes,
		int64(9007199254740993),
	)

	requireMeasurement(
		t,
		resource.MaxMemoryBytes,
		int64(math.MaxInt64),
	)

	requireMeasurement(t, resource.DiskBytes, int64(0))
	requireMeasurement(t, resource.MaxDiskBytes, int64(0))
}

func TestDecodeClusterResourceFractionalCPUCapacity(t *testing.T) {
	resource := requireResourceJSON(
		t,
		`{
			"id":"lxc/101",
			"type":"lxc",
			"vmid":101,
			"cpu":1.025,
			"maxcpu":1.5
		}`,
	)

	requireMeasurement(t, resource.CPU, 1.025)
	requireMeasurement(t, resource.MaxCPU, 1.5)
}

func TestDecodeClusterResourceSharedStorage(t *testing.T) {
	tests := []struct {
		input string
		want  bool
	}{
		{"0", false},
		{"1", true},
		{"false", false},
		{"true", true},
	}

	for _, tt := range tests {
		resource := requireResourceJSON(
			t,
			`{
				"id":"storage/pve01/local",
				"type":"storage",
				"node":"pve01",
				"storage":"local",
				"shared":`+tt.input+`
			}`,
		)

		requireMeasurement(t, resource.Shared, tt.want)
	}
}

func TestDecodeClusterResourceGuestMigration(t *testing.T) {
	first := requireResourceJSON(
		t,
		`{
			"id":"qemu/100",
			"type":"qemu",
			"vmid":100,
			"node":"pve01"
		}`,
	)

	second := requireResourceJSON(
		t,
		`{
			"id":"qemu/100",
			"type":"qemu",
			"vmid":100,
			"node":"pve02"
		}`,
	)

	if first.ID != second.ID ||
		first.Type != second.Type ||
		*first.VMID != *second.VMID ||
		first.Node == second.Node {
		t.Fatal("guest placement altered resource identity")
	}
}

func TestDecodeClusterResourcesRejectsInvalidEnvelope(t *testing.T) {
	tests := []string{
		"",
		"null",
		"[]",
		"{}",
		`{"data":null}`,
		`{"data":{}}`,
		`{"data":"resources"}`,
		`{"data":[],"data":[]}`,
		`{"data":[]}[]`,
		`{"data":[`,
		`{"data":[],"errors":{"failure":"synthetic"}}`,
	}

	for index, body := range tests {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			result, err := decodeClusterResources(
				context.Background(),
				[]byte(body),
			)

			if !errors.Is(err, ErrInvalidResponse) ||
				result.Resources != nil ||
				result.UnsupportedResourceCount != 0 {
				t.Fatal("invalid resource envelope accepted")
			}
		})
	}
}

func TestDecodeClusterResourcesRejectsMalformedRows(t *testing.T) {
	tests := []string{
		`null`,
		`[]`,
		`42`,
		`{}`,
		`{"id":"node/pve01"}`,
		`{"type":"node"}`,
		`{"id":"","type":"node"}`,
		`{"id":"node/pve01","type":null}`,
		`{"id":"node/pve01","type":"node","type":"pool"}`,
		`{"id":"node/pve01","type":"node","cpu":0,"cpu":1}`,
		`{"id":"node/pve01","type":"node","node":"pve02"}`,
		`{"id":"node/../pve01","type":"node"}`,
		`{"id":"qemu/100","type":"lxc","vmid":100}`,
		`{"id":"qemu/100","type":"qemu"}`,
		`{"id":"qemu/100","type":"qemu","vmid":101}`,
		`{"id":"qemu/100","type":"qemu","vmid":"100"}`,
		`{"id":"qemu/99","type":"qemu","vmid":99}`,
		`{"id":"qemu/1000000000","type":"qemu","vmid":1000000000}`,
		`{"id":"storage/pve01/local","type":"storage","node":"pve02","storage":"local"}`,
		`{"id":"storage/pve01/local","type":"storage","node":"pve01","storage":"other"}`,
		`{"id":"node/pve01","type":"node","cpu":-0.1}`,
		`{"id":"node/pve01","type":"node","cpu":"0.1"}`,
		`{"id":"node/pve01","type":"node","cpu":1e999}`,
		`{"id":"node/pve01","type":"node","maxcpu":-1}`,
		`{"id":"node/pve01","type":"node","mem":-1}`,
		`{"id":"node/pve01","type":"node","mem":1.5}`,
		`{"id":"node/pve01","type":"node","mem":9223372036854775808}`,
		`{"id":"node/pve01","type":"node","mem":"9223372036854775808"}`,
		`{"id":"node/pve01","type":"node","mem":"-1"}`,
		`{"id":"node/pve01","type":"node","mem":"01"}`,
		`{"id":"node/pve01","type":"node","mem":"1e3"}`,
		`{"id":"node/pve01","type":"node","mem":true}`,
		`{"id":"node/pve01","type":"node","uptime":1.5}`,
		`{"id":"node/pve01","type":"node","uptime":"10"}`,
		`{"id":"node/pve01","type":"node","status":42}`,
		`{"id":"node/pve01","type":"node","name":"bad\nname"}`,
		`{"id":"node/pve01","type":"node","name":"\ud800"}`,
		`{"id":"node/pve01","type":"node","shared":2}`,
		`{"id":"node/pve01","type":"node","shared":"1"}`,
	}

	for index, row := range tests {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			// Prefix the invalid row with a valid one
			// to verify atomic response rejection.
			body := `{"data":[` +
				`{"id":"node/valid","type":"node"},` +
				row +
				`]}`

			result, err := decodeClusterResources(
				context.Background(),
				[]byte(body),
			)

			if !errors.Is(err, ErrInvalidResponse) {
				t.Fatal("malformed resource accepted")
			}

			if result.Resources != nil ||
				result.UnsupportedResourceCount != 0 {
				t.Fatal("partial resource observation returned")
			}
		})
	}
}

func TestDecodeClusterResourcesRejectsDuplicateIdentity(t *testing.T) {
	result, err := decodeClusterResources(
		context.Background(),
		[]byte(`{
			"data": [
				{
					"id":"qemu/100",
					"type":"qemu",
					"vmid":100,
					"node":"pve01"
				},
				{
					"id":"qemu/100",
					"type":"qemu",
					"vmid":100,
					"node":"pve02"
				}
			]
		}`),
	)

	if !errors.Is(err, ErrInvalidResponse) ||
		result.Resources != nil {
		t.Fatal("duplicate guest identity accepted")
	}
}

func makeClusterResourceResponse(
	count int,
	supported bool,
) []byte {
	var body strings.Builder

	body.WriteString(`{"data":[`)

	for index := 0; index < count; index++ {
		if index != 0 {
			body.WriteByte(',')
		}

		if supported {
			fmt.Fprintf(
				&body,
				`{"id":"qemu/%d","type":"qemu","vmid":%d}`,
				index+100,
				index+100,
			)
		} else {
			fmt.Fprintf(
				&body,
				`{"id":"pool/%d","type":"pool"}`,
				index,
			)
		}
	}

	body.WriteString(`]}`)

	return []byte(body.String())
}

func TestDecodeClusterResourcesSupportedLimit(t *testing.T) {
	maximum := connectors.MaxResourcesPerCollection

	result, err := decodeClusterResources(
		context.Background(),
		makeClusterResourceResponse(maximum, true),
	)

	if err != nil ||
		len(result.Resources) != maximum {
		t.Fatal("maximum supported resource count rejected")
	}

	result, err = decodeClusterResources(
		context.Background(),
		makeClusterResourceResponse(maximum+1, true),
	)

	if !errors.Is(err, ErrResourceLimit) ||
		result.Resources != nil {
		t.Fatal("supported resource limit was not enforced")
	}
}

func TestDecodeClusterResourcesTotalRowLimit(t *testing.T) {
	result, err := decodeClusterResources(
		context.Background(),
		makeClusterResourceResponse(
			MaxClusterResourceRows,
			false,
		),
	)

	if err != nil ||
		result.UnsupportedResourceCount !=
			MaxClusterResourceRows {
		t.Fatal("maximum total row count rejected")
	}

	result, err = decodeClusterResources(
		context.Background(),
		makeClusterResourceResponse(
			MaxClusterResourceRows+1,
			false,
		),
	)

	if !errors.Is(err, ErrResourceLimit) ||
		result.Resources != nil ||
		result.UnsupportedResourceCount != 0 {
		t.Fatal("unsupported rows bypassed resource limit")
	}
}

func TestDecodeClusterResourcesResponseSizeLimit(t *testing.T) {
	body := make(
		[]byte,
		connectors.MaxHTTPSResponseBodyBytes+1,
	)

	result, err := decodeClusterResources(
		context.Background(),
		body,
	)

	if !errors.Is(err, ErrResourceLimit) ||
		result.Resources != nil {
		t.Fatal("oversized response accepted")
	}
}

func TestDecodeClusterResourcesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	result, err := decodeClusterResources(
		ctx,
		[]byte(testClusterResourcesJSON),
	)

	if !errors.Is(err, context.Canceled) ||
		result.Resources != nil {
		t.Fatal("canceled decoding returned resource data")
	}
}

func TestDecodeClusterResourcesRejectsInvalidUTF8(t *testing.T) {
	body := []byte(
		`{"data":[{"id":"node/pve","type":"node","name":"x"}]}`,
	)

	index := strings.Index(string(body), `"x"`)

	body[index+1] = 0xff

	result, err := decodeClusterResources(
		context.Background(),
		body,
	)

	if !errors.Is(err, ErrInvalidResponse) ||
		result.Resources != nil {
		t.Fatal("invalid UTF-8 response accepted")
	}
}

func TestDecodeObjectFieldLimit(t *testing.T) {
	var body strings.Builder

	body.WriteByte('{')

	for index := 0; index <= maxResponseObjectFields; index++ {
		if index != 0 {
			body.WriteByte(',')
		}

		fmt.Fprintf(
			&body,
			`"field%d":0`,
			index,
		)
	}

	body.WriteByte('}')

	fields, err := decodeObject(
		[]byte(body.String()),
	)

	if fields != nil ||
		!errors.Is(err, ErrResourceLimit) {
		t.Fatal("object field limit was not enforced")
	}
}

func TestDecodeErrorSanitization(t *testing.T) {
	const marker = "synthetic-sensitive-upstream-value"

	result, err := decodeClusterResources(
		context.Background(),
		[]byte(`{
			"data": [{
				"id":"node/pve",
				"type":"node",
				"mem":"`+marker+`"
			}]
		}`),
	)

	if result.Resources != nil ||
		!errors.Is(err, ErrInvalidResponse) ||
		strings.Contains(err.Error(), marker) {
		t.Fatal("decoding exposed upstream diagnostics")
	}
}

func TestDecodeResourceLimitClassification(t *testing.T) {
	classification, err := ClassifyError(
		ErrResourceLimit,
	)

	if err != nil ||
		classification != connectors.CollectionResourceLimit {
		t.Fatal("resource limit incorrectly classified")
	}
}
