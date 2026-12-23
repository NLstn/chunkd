package api

import (
	"github.com/NLstn/chunkd/internal/domain"
	"github.com/NLstn/chunkd/internal/minecraft"
	odata "github.com/nlstn/go-odata"
	"net/http"
	"reflect"
)

func (a *app) registerServerAdmin() error {
	params := []odata.ParameterDefinition{}
	for _, name := range []string{"Name", "JavaPath"} {
		params = append(params, odata.ParameterDefinition{Name: name, Type: reflect.TypeOf(""), Required: true})
	}
	for _, name := range []string{"MemoryMB", "Port"} {
		params = append(params, odata.ParameterDefinition{Name: name, Type: reflect.TypeOf(int64(0)), Required: true})
	}
	if err := a.service.RegisterAction(odata.ActionDefinition{Name: "UpdateHostConfig", IsBound: true, EntitySet: "Servers", Parameters: params, Handler: func(w http.ResponseWriter, r *http.Request, entity any, p map[string]any) error {
		err := a.minecraft.UpdateHostConfig(r.Context(), entity.(*domain.Server).ID, minecraft.HostConfig{Name: p["Name"].(string), JavaPath: p["JavaPath"].(string), MemoryMB: p["MemoryMB"].(int64), Port: p["Port"].(int64)})
		if err != nil {
			return jobResponse(w, domain.Job{}, err)
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}}); err != nil {
		return err
	}
	return a.service.RegisterAction(odata.ActionDefinition{Name: "RemoveServer", IsBound: true, EntitySet: "Servers", Parameters: []odata.ParameterDefinition{{Name: "Confirmation", Type: reflect.TypeOf(""), Required: true}}, Handler: func(w http.ResponseWriter, _ *http.Request, entity any, p map[string]any) error {
		if err := a.minecraft.RemoveServer(entity.(*domain.Server).ID, p["Confirmation"].(string)); err != nil {
			return jobResponse(w, domain.Job{}, err)
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}})
}
