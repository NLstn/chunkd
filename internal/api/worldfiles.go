package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"regexp"

	"github.com/NLstn/chunkd/internal/domain"
	"github.com/NLstn/chunkd/internal/minecraft"
	odata "github.com/nlstn/go-odata"
)

var worldActionPath = regexp.MustCompile(`^/odata/Servers\([1-9][0-9]*\)/(?:Chunkd\.)?(ListWorld|ReadWorld|MakeWorldDir|UploadWorld|RenameWorld|RemoveWorld|CancelBackupJob|BackupSettings|SetBackupQuota|ListBackups|ReadBackupTransfer|ReadBackup|CreateBackup|RestoreBackup)$`)
var worldUploadPath = regexp.MustCompile(`^/odata/Servers\([1-9][0-9]*\)/(?:Chunkd\.)?UploadWorld$`)

func strParam(name string) odata.ParameterDefinition {
	return odata.ParameterDefinition{Name: name, Type: reflect.TypeOf(""), Required: true}
}
func numParam(name string) odata.ParameterDefinition {
	return odata.ParameterDefinition{Name: name, Type: reflect.TypeOf(int64(0)), Required: true}
}
func worldJSON(w http.ResponseWriter, value any, err error) error {
	if err != nil {
		return detailsError(err)
	}
	w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(w).Encode(map[string]any{"value": value})
}
func worldResult(w http.ResponseWriter, err error) error {
	if err != nil {
		return detailsError(err)
	}
	w.WriteHeader(204)
	return nil
}
func (a *app) registerWorldFiles() error {
	for _, def := range []odata.ActionDefinition{
		{Name: "ListWorld", Parameters: []odata.ParameterDefinition{strParam("Path")}, ReturnType: reflect.TypeOf([]minecraft.WorldEntry{}), Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			v, err := a.minecraft.ListWorld(e.(*domain.Server).ID, p["Path"].(string))
			return worldJSON(w, v, err)
		}},
		{Name: "ReadWorld", Parameters: []odata.ParameterDefinition{strParam("Path"), numParam("Offset")}, ReturnType: reflect.TypeOf(minecraft.WorldChunk{}), Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			v, err := a.minecraft.ReadWorld(e.(*domain.Server).ID, p["Path"].(string), p["Offset"].(int64))
			return worldJSON(w, v, err)
		}},
		{Name: "MakeWorldDir", Parameters: []odata.ParameterDefinition{strParam("Path")}, Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			return worldResult(w, a.minecraft.MakeWorldDir(e.(*domain.Server).ID, p["Path"].(string)))
		}},
		{Name: "UploadWorld", Parameters: []odata.ParameterDefinition{strParam("Path"), strParam("Token"), strParam("Data"), strParam("ExpectedModified"), numParam("Offset"), numParam("Total"), {Name: "Replace", Type: reflect.TypeOf(false), Required: true}}, Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			return worldResult(w, a.minecraft.UploadWorld(e.(*domain.Server).ID, p["Path"].(string), p["Token"].(string), p["Data"].(string), p["ExpectedModified"].(string), p["Offset"].(int64), p["Total"].(int64), p["Replace"].(bool)))
		}},
		{Name: "RenameWorld", Parameters: []odata.ParameterDefinition{strParam("Path"), strParam("NewPath")}, Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			return worldResult(w, a.minecraft.RenameWorld(e.(*domain.Server).ID, p["Path"].(string), p["NewPath"].(string)))
		}},
		{Name: "RemoveWorld", Parameters: []odata.ParameterDefinition{strParam("Path"), strParam("Confirm")}, Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			return worldResult(w, a.minecraft.RemoveWorld(e.(*domain.Server).ID, p["Path"].(string), p["Confirm"].(string)))
		}},
		{Name: "CancelBackupJob", Parameters: []odata.ParameterDefinition{numParam("JobID")}, Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			return worldResult(w, a.minecraft.CancelBackupJob(e.(*domain.Server).ID, p["JobID"].(int64)))
		}},
		{Name: "BackupSettings", ReturnType: reflect.TypeOf(minecraft.BackupSettings{}), Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			v, err := a.minecraft.BackupSettings(e.(*domain.Server).ID)
			return worldJSON(w, v, err)
		}},
		{Name: "SetBackupQuota", Parameters: []odata.ParameterDefinition{numParam("Bytes")}, Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			return worldResult(w, a.minecraft.SetBackupQuota(e.(*domain.Server).ID, p["Bytes"].(int64)))
		}},
		{Name: "ListBackups", ReturnType: reflect.TypeOf([]minecraft.WorldBackup{}), Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			v, err := a.minecraft.ListBackups(e.(*domain.Server).ID)
			return worldJSON(w, v, err)
		}},
		{Name: "ReadBackupTransfer", Parameters: []odata.ParameterDefinition{strParam("Name"), numParam("Offset"), strParam("TransferID")}, ReturnType: reflect.TypeOf(minecraft.WorldChunk{}), Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			v, err := a.minecraft.ReadBackup(e.(*domain.Server).ID, p["Name"].(string), p["Offset"].(int64), p["TransferID"].(string))
			return worldJSON(w, v, err)
		}},
		{Name: "ReadBackup", Parameters: []odata.ParameterDefinition{strParam("Name"), numParam("Offset")}, ReturnType: reflect.TypeOf(minecraft.WorldChunk{}), Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			v, err := a.minecraft.ReadBackup(e.(*domain.Server).ID, p["Name"].(string), p["Offset"].(int64))
			return worldJSON(w, v, err)
		}},
		{Name: "CreateBackup", ReturnType: reflect.TypeOf(domain.Job{}), Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			j, err := a.minecraft.CreateBackup(e.(*domain.Server).ID)
			return jobResponse(w, j, err)
		}},
		{Name: "RestoreBackup", Parameters: []odata.ParameterDefinition{strParam("Name"), strParam("Confirm")}, ReturnType: reflect.TypeOf(domain.Job{}), Handler: func(w http.ResponseWriter, r *http.Request, e any, p map[string]any) error {
			j, err := a.minecraft.RestoreBackup(e.(*domain.Server).ID, p["Name"].(string), p["Confirm"].(string))
			return jobResponse(w, j, err)
		}},
	} {
		def.IsBound = true
		def.EntitySet = "Servers"
		if err := a.service.RegisterAction(def); err != nil {
			return err
		}
	}
	return nil
}
