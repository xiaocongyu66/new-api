package ops

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	channel "github.com/QuantumNous/new-api/internal/catalog"
	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/common/dbx"
	"github.com/QuantumNous/new-api/internal/egress"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPriceFetchFallsBackToSub2APICatalogueWithoutInference(t *testing.T) {
	withSnapshotDB(t)
	require.NoError(t, dbx.DB.AutoMigrate(&channel.Channel{}, &UpstreamPriceSyncStatus{}))
	setting := egress.GetFetchSetting()
	previous := *setting
	setting.AllowPrivateIp = true
	setting.AllowedPorts = nil
	t.Cleanup(func() { *setting = previous })

	plazaCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		if r.URL.Path == "/api/v1/model-plaza" {
			plazaCalls++
			_, _ = w.Write([]byte(sub2apiPricesFixture))
			return
		}
		assert.Equal(t, "/api/pricing", r.URL.Path)
		http.NotFound(w, r)
	}))
	defer srv.Close()
	ch := channel.Channel{Id: 7, Name: "upstream", BaseURL: &srv.URL, OtherSettings: `{"jk_group_id":"7"}`}
	require.NoError(t, dbx.DB.Create(&ch).Error)
	body := fmt.Sprintf(`{"upstreams":[{"id":7,"name":"upstream","base_url":%q,"endpoint":"/api/pricing"}],"timeout":10}`, srv.URL)
	recorder := proxyNodeContext(t, http.MethodPost, "/api/ratio_sync/fetch", "/api/ratio_sync/fetch", body, FetchUpstreamRatios)
	assert.Equal(t, http.StatusOK, recorder.Code)
	var doc struct {
		Success bool `json:"success"`
		Data    struct {
			Results []struct {
				Status string `json:"status"`
				Error  string `json:"error"`
			} `json:"test_results"`
		} `json:"data"`
	}
	require.NoError(t, common.Unmarshal(recorder.Body.Bytes(), &doc))
	require.True(t, doc.Success)
	require.Len(t, doc.Data.Results, 1)
	assert.Equal(t, "success", doc.Data.Results[0].Status, doc.Data.Results[0].Error)
	assert.Equal(t, 1, plazaCalls)
	var snapshots []UpstreamPriceSnapshot
	require.NoError(t, dbx.DB.Where("source = ?", "upstream(7)").Find(&snapshots).Error)
	assert.NotEmpty(t, snapshots)
}
