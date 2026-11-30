package controllers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
)

func TestPolizaIncludeVacioResponde400(t *testing.T) {
	for _, include := range []string{",", "amparos,", ",amparos", "amparos,,estados"} {
		t.Run(fmt.Sprintf("include=%q", include), func(t *testing.T) {
			ruta := "/v1/polizas?include=" + url.QueryEscape(include)
			codigo, r := solicitar(t, http.MethodGet, ruta, "")
			if codigo != http.StatusBadRequest || r.Success || string(r.Status) != `"400"` {
				t.Fatalf("se esperaba 400 por include vacío, llegó %d %+v", codigo, r)
			}
		})
	}
}

func TestPolizaIncludeConYSinFields(t *testing.T) {
	conectar(t)
	contrato := crear(t, "/v1/contratos-generales", `{"unidad_ejecutora_id":1,"vigencia_id":2026}`)
	id := crear(t, "/v1/polizas", fmt.Sprintf(`{"contrato_general_id":{"id":%d}}`, contrato))

	tests := []struct {
		name           string
		parametros     string
		codigo         int
		incluirAmparos bool
	}{
		{name: "include válido", parametros: "include=amparos", codigo: http.StatusOK, incluirAmparos: true},
		{name: "include inválido", parametros: "include=no_existe", codigo: http.StatusBadRequest},
		{name: "include válido con fields", parametros: "fields=NumeroPoliza&include=amparos", codigo: http.StatusOK, incluirAmparos: true},
		{name: "include inválido con fields", parametros: "fields=NumeroPoliza&include=no_existe", codigo: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ruta := fmt.Sprintf("/v1/polizas?query=Id:%d&%s", id, tt.parametros)
			codigo, r := solicitar(t, http.MethodGet, ruta, "")
			if codigo != tt.codigo {
				t.Fatalf("se esperaba %d, llegó %d: %+v", tt.codigo, codigo, r)
			}
			if tt.incluirAmparos {
				var lista []map[string]json.RawMessage
				if err := json.Unmarshal(r.Data, &lista); err != nil {
					t.Fatalf("Data no es una lista JSON válida: %v; %s", err, r.Data)
				}
				if len(lista) != 1 {
					t.Fatalf("se esperaba una póliza, llegó %s", r.Data)
				}
				if _, ok := lista[0]["amparos"]; !ok {
					t.Fatalf("la respuesta no contiene la relación amparos: %s", r.Data)
				}
			}
		})
	}
}

func TestPolizaController(t *testing.T) {
	probarCrud(t, "/v1/polizas")
}
