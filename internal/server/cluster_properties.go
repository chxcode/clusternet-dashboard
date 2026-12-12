package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/chxcode/clusternet-dashboard/internal/kube"
)

func WithClusterPropertyEditing(enabled bool, hosts ...string) Option {
	return func(o *options) {
		o.clusterPropertyEditing = enabled
		o.clusterPropertyHosts = writeHostSet(hosts)
	}
}

func (o options) clusterProperties(w http.ResponseWriter, r *http.Request) {
	if !o.allowWorkspaceWrite(w, r, o.clusterPropertyEditing, o.clusterPropertyHosts) {
		return
	}
	reader := json.NewDecoder(http.MaxBytesReader(w, r.Body, 512<<10))
	reader.DisallowUnknownFields()
	var p kube.ClusterPropertyRequest
	if reader.Decode(&p) != nil || !errors.Is(reader.Decode(&struct{}{}), io.EOF) {
		http.Error(w, "invalid property request", http.StatusBadRequest)
		return
	}
	ns, name := r.PathValue("namespace"), r.PathValue("name")
	var result *kube.ClusterProperties
	var err error
	if r.Method == http.MethodPost {
		result, err = o.explorer.ReadClusterProperties(r.Context(), ns, name, p.UID)
	} else {
		result, err = o.explorer.ChangeClusterProperties(r.Context(), ns, name, p)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(result)(w, r)
}
