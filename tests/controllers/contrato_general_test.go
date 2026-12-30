package controllers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"
)

func TestContratoGeneralIncludeVacioResponde400(t *testing.T) {
	for _, include := range []string{",", "estados,", ",estados", "estados,,convenios"} {
		t.Run(fmt.Sprintf("include=%q", include), func(t *testing.T) {
			ruta := "/v1/contratos-generales?include=" + url.QueryEscape(include)
			codigo, r := solicitar(t, http.MethodGet, ruta, "")
			if codigo != http.StatusBadRequest || r.Success || string(r.Status) != `"400"` {
				t.Fatalf("se esperaba 400 por include vacío, llegó %d %+v", codigo, r)
			}
		})
	}
}

func TestContratoGeneralIncludeConYSinFields(t *testing.T) {
	conectar(t)
	id := crear(t, "/v1/contratos-generales", `{"unidad_ejecutora_id":1,"vigencia_id":2026}`)

	tests := []struct {
		name           string
		parametros     string
		codigo         int
		incluirEstados bool
	}{
		{name: "include válido", parametros: "include=estados", codigo: http.StatusOK, incluirEstados: true},
		{name: "include inválido", parametros: "include=no_existe", codigo: http.StatusBadRequest},
		{name: "include válido con fields", parametros: "fields=Activo&include=estados", codigo: http.StatusOK, incluirEstados: true},
		{name: "include inválido con fields", parametros: "fields=Activo&include=no_existe", codigo: http.StatusBadRequest},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ruta := fmt.Sprintf("/v1/contratos-generales?query=Id:%d&%s", id, tt.parametros)
			codigo, r := solicitar(t, http.MethodGet, ruta, "")
			if codigo != tt.codigo {
				t.Fatalf("se esperaba %d, llegó %d: %+v", tt.codigo, codigo, r)
			}
			if tt.incluirEstados {
				var lista []map[string]json.RawMessage
				if err := json.Unmarshal(r.Data, &lista); err != nil {
					t.Fatalf("Data no es una lista JSON válida: %v; %s", err, r.Data)
				}
				if len(lista) != 1 {
					t.Fatalf("se esperaba un contrato, llegó %s", r.Data)
				}
				if _, ok := lista[0]["estados"]; !ok {
					t.Fatalf("la respuesta no contiene la relación estados: %s", r.Data)
				}
			}
		})
	}
}

func TestContratoGeneralController(t *testing.T) {
	probarCrud(t, "/v1/contratos-generales")
}

// Prueba de punta a punta contra PostgreSQL: contrato, póliza, estados,
// documento, arrendamiento, CDP y RP.
func TestFlujoContratoPolizaEstados(t *testing.T) {
	conectar(t)
	numero := fmt.Sprintf("IT-%d", time.Now().UnixNano())

	contrato := crear(t, "/v1/contratos-generales", `{"unidad_ejecutora_id":1,"numero_contrato":"`+numero+`","vigencia_id":2026,"fecha_suscripcion":"2026-03-01T00:00:00Z","valor_pesos":1500000.5}`)

	// Sin número de contrato se guarda NULL: varios contratos sin suscribir no chocan con el UNIQUE.
	crear(t, "/v1/contratos-generales", `{"unidad_ejecutora_id":1,"vigencia_id":2026}`)
	crear(t, "/v1/contratos-generales", `{"unidad_ejecutora_id":1,"vigencia_id":2026}`)

	// numero_contrato + vigencia_id son únicos.
	// Responde 409 con el JSON de customerror.
	if codigo, r := solicitar(t, http.MethodPost, "/v1/contratos-generales", `{"unidad_ejecutora_id":1,"numero_contrato":"`+numero+`","vigencia_id":2026}`); codigo != http.StatusConflict || r.Success || string(r.Status) != `"409"` {
		t.Fatalf("duplicado: se esperaba 409, llegó %d %+v", codigo, r)
	}

	// PUT solo cambia lo enviado.
	codigo, r := solicitar(t, http.MethodPut, fmt.Sprintf("/v1/contratos-generales/%d", contrato), `{"objeto":"Objeto nuevo"}`)
	var actualizado struct {
		Objeto           *string
		NumeroContrato   *string    `json:"numero_contrato"`
		FechaSuscripcion *time.Time `json:"fecha_suscripcion"`
		Activo           bool
	}
	_ = json.Unmarshal(r.Data, &actualizado)
	if codigo != http.StatusOK || *actualizado.Objeto != "Objeto nuevo" || *actualizado.NumeroContrato != numero || actualizado.FechaSuscripcion == nil || !actualizado.Activo {
		t.Fatalf("actualizar: %d %s", codigo, r.Data)
	}

	// PUT no permite cambiar el Id del registro.
	if codigo, _ := solicitar(t, http.MethodPut, fmt.Sprintf("/v1/contratos-generales/%d", contrato), `{"id":999999,"objeto":"Otro"}`); codigo != http.StatusBadRequest {
		t.Fatalf("PUT con otro Id: se esperaba 400, llegó %d", codigo)
	}

	// Relación con un contrato que no existe.
	if codigo, _ := solicitar(t, http.MethodPost, "/v1/polizas", `{"contrato_general_id":{"id":999999}}`); codigo != http.StatusBadRequest {
		t.Fatalf("póliza con contrato inexistente: se esperaba 400, llegó %d", codigo)
	}

	poliza := crear(t, "/v1/polizas", fmt.Sprintf(`{"contrato_general_id":{"id":%d},"numero_poliza":"P-1","fecha_inicio":"2026-03-01T00:00:00Z"}`, contrato))
	crear(t, "/v1/amparos-polizas", fmt.Sprintf(`{"contrato_general_id":{"id":%d},"amparo_id":1}`, contrato))
	crear(t, "/v1/amparos-polizas", fmt.Sprintf(`{"contrato_general_id":{"id":%d},"poliza_id":{"id":%d},"amparo_id":2}`, contrato, poliza))
	crear(t, "/v1/estados-poliza", fmt.Sprintf(`{"poliza_id":{"id":%d},"estado_parametro_id":5,"usuario_id":1}`, poliza))
	crear(t, "/v1/estados-poliza", fmt.Sprintf(`{"poliza_id":{"id":%d},"estado_parametro_id":6,"usuario_id":1}`, poliza))

	// Estado vigente de la póliza: el más reciente.
	codigo, r = solicitar(t, http.MethodGet, fmt.Sprintf("/v1/estados-poliza?query=poliza_id.id:%d&sortby=fecha_creacion,id&order=desc&limit=1", poliza), "")
	var estadosPoliza []struct {
		EstadoParametroId int `json:"estado_parametro_id"`
	}
	_ = json.Unmarshal(r.Data, &estadosPoliza)
	if codigo != http.StatusOK || len(estadosPoliza) != 1 || estadosPoliza[0].EstadoParametroId != 6 {
		t.Fatalf("estado vigente: %d %s", codigo, r.Data)
	}

	// Amparos de la póliza (el otro amparo aún no tiene póliza).
	codigo, r = solicitar(t, http.MethodGet, fmt.Sprintf("/v1/amparos-polizas?query=poliza_id.id:%d", poliza), "")
	var amparos []interface{}
	_ = json.Unmarshal(r.Data, &amparos)
	if codigo != http.StatusOK || len(amparos) != 1 {
		t.Fatalf("amparos de la póliza: %d %s", codigo, r.Data)
	}

	// Estado del contrato: el nuevo queda como actual y el anterior deja de serlo.
	crear(t, "/v1/estados-contrato", fmt.Sprintf(`{"contrato_general_id":{"id":%d},"estado_parametro_id":1,"usuario_id":1}`, contrato))
	crear(t, "/v1/estados-contrato", fmt.Sprintf(`{"contrato_general_id":{"id":%d},"estado_parametro_id":2,"usuario_id":1}`, contrato))
	codigo, r = solicitar(t, http.MethodGet, fmt.Sprintf("/v1/estados-contrato?query=contrato_general_id.id:%d,actual:true", contrato), "")
	var actuales []struct {
		EstadoParametroId int `json:"estado_parametro_id"`
	}
	_ = json.Unmarshal(r.Data, &actuales)
	if codigo != http.StatusOK || len(actuales) != 1 || actuales[0].EstadoParametroId != 2 {
		t.Fatalf("estado actual: %d %s", codigo, r.Data)
	}

	// Documento polimórfico: la entidad debe existir.
	crear(t, "/v1/documentos-contratos", fmt.Sprintf(`{"entidad_tipo":"poliza","entidad_id":%d}`, poliza))
	if codigo, _ := solicitar(t, http.MethodPost, "/v1/documentos-contratos", `{"entidad_tipo":"acta_inicio","entidad_id":999999}`); codigo != http.StatusBadRequest {
		t.Fatalf("documento de acta inexistente: se esperaba 400, llegó %d", codigo)
	}

	// Contrato de arrendamiento: uno por contrato.
	cuerpo := fmt.Sprintf(`{"contrato_general_id":{"id":%d},"valor_arrendamiento":100}`, contrato)
	crear(t, "/v1/contratos-arrendamiento", cuerpo)
	if codigo, _ := solicitar(t, http.MethodPost, "/v1/contratos-arrendamiento", cuerpo); codigo != http.StatusConflict {
		t.Fatalf("segundo arrendamiento: se esperaba 409, llegó %d", codigo)
	}

	// CDP y RP.
	cdp := crear(t, "/v1/disponibilidades-presupuestales", fmt.Sprintf(`{"contrato_general_id":{"id":%d},"numero_cdp_id":10,"vigencia_cdp_id":2026}`, contrato))
	crear(t, "/v1/registros-presupuestales", fmt.Sprintf(`{"disponibilidad_presupuestal_id":{"id":%d},"numero_registro_presupuestal":20}`, cdp))

	// Borrado lógico.
	if codigo, _ := solicitar(t, http.MethodDelete, fmt.Sprintf("/v1/polizas/%d", poliza), ""); codigo != http.StatusOK {
		t.Fatalf("eliminar póliza: %d", codigo)
	}
	codigo, r = solicitar(t, http.MethodGet, fmt.Sprintf("/v1/polizas/%d", poliza), "")
	var p struct{ Activo bool }
	_ = json.Unmarshal(r.Data, &p)
	if codigo != http.StatusOK || p.Activo {
		t.Fatalf("la póliza debe seguir existiendo con Activo = false: %d %s", codigo, r.Data)
	}
	if codigo, _ := solicitar(t, http.MethodGet, "/v1/polizas/999999", ""); codigo != http.StatusNotFound {
		t.Fatalf("póliza inexistente: se esperaba 404, llegó %d", codigo)
	}
}

// Conteos que usa el MID para el consecutivo y el número de contrato: cuentan por
// unidad y vigencia, activos e inactivos, y el de número de contrato cuenta cada
// contrato una vez aunque tenga el estado repetido o ya no sea el actual.
func TestConteosParaElMid(t *testing.T) {
	conectar(t)
	unidad := time.Now().UnixNano()%1000000000 + 1000
	contar := func(ruta, cuerpo string) int {
		t.Helper()
		codigo, r := solicitar(t, http.MethodPost, ruta, cuerpo)
		var n int
		if err := json.Unmarshal(r.Data, &n); codigo != http.StatusOK || string(r.Status) != "200" || err != nil {
			t.Fatalf("POST %s: %d %s %s", ruta, codigo, r.Status, r.Data)
		}
		return n
	}
	consecutivo := fmt.Sprintf(`{"unidad_ejecutora_id":%d,"vigencia_id":7001}`, unidad)
	if n := contar("/v1/contratos-generales/conteo-consecutivo", consecutivo); n != 0 {
		t.Fatalf("unidad sin contratos: se esperaba 0, llegó %d", n)
	}
	if codigo, _ := solicitar(t, http.MethodPost, "/v1/contratos-generales/conteo-consecutivo", fmt.Sprintf(`{"unidad_ejecutora_id":%d}`, unidad)); codigo != http.StatusBadRequest {
		t.Fatalf("conteo-consecutivo sin vigencia_id: se esperaba 400, llegó %d", codigo)
	}

	uno := crear(t, "/v1/contratos-generales", fmt.Sprintf(`{"unidad_ejecutora_id":%d,"vigencia_id":7001}`, unidad))
	dos := crear(t, "/v1/contratos-generales", fmt.Sprintf(`{"unidad_ejecutora_id":%d,"vigencia_id":7001}`, unidad))
	crear(t, "/v1/contratos-generales", fmt.Sprintf(`{"unidad_ejecutora_id":%d,"vigencia_id":7002}`, unidad))
	esperar(t, http.MethodDelete, fmt.Sprintf("/v1/contratos-generales/%d", dos), "", http.StatusOK)

	// El MID llama la ruta con barra final.
	for _, ruta := range []string{"/v1/contratos-generales/conteo-consecutivo", "/v1/contratos-generales/conteo-consecutivo/"} {
		if n := contar(ruta, consecutivo); n != 2 {
			t.Fatalf("%s: se esperaban 2 contratos, llegó %d", ruta, n)
		}
	}
	// El contador se reinicia en cada vigencia.
	if n := contar("/v1/contratos-generales/conteo-consecutivo", fmt.Sprintf(`{"unidad_ejecutora_id":%d,"vigencia_id":7002}`, unidad)); n != 1 {
		t.Fatalf("conteo-consecutivo de la otra vigencia: se esperaba 1, llegó %d", n)
	}

	estado := func(contrato, parametro int) {
		crear(t, "/v1/estados-contrato", fmt.Sprintf(`{"contrato_general_id":{"id":%d},"estado_parametro_id":%d,"usuario_id":1}`, contrato, parametro))
	}
	estado(uno, 5)
	estado(uno, 6)
	estado(uno, 5)
	estado(dos, 5)
	numero := fmt.Sprintf(`{"unidad_ejecutora_id":%d,"vigencia_id":7001,"estado":5}`, unidad)
	if n := contar("/v1/contratos-generales/conteo-numero-contrato/", numero); n != 2 {
		t.Fatalf("conteo-numero-contrato: se esperaban 2 contratos, llegó %d", n)
	}
	if n := contar("/v1/contratos-generales/conteo-numero-contrato", fmt.Sprintf(`{"unidad_ejecutora_id":%d,"vigencia_id":7002,"estado":5}`, unidad)); n != 0 {
		t.Fatalf("vigencia sin contratos en ese estado: se esperaba 0, llegó %d", n)
	}
}

// GET / devuelve Metadata como el CRUD en NestJS: total de registros que cumplen
// query (sin limit ni offset) y la paginación que usa el paginador del MF.
func TestMetadataDelGetAll(t *testing.T) {
	conectar(t)
	unidad := time.Now().UnixNano()%1000000000 + 1000
	var contratos []int
	for i := 0; i < 3; i++ {
		contratos = append(contratos, crear(t, "/v1/contratos-generales", fmt.Sprintf(`{"unidad_ejecutora_id":%d,"vigencia_id":2026}`, unidad)))
	}
	type metadata struct {
		Total, Limit, Offset, CurrentPage, TotalPages int64
		HasNextPage, HasPreviousPage                  bool
	}
	pedir := func(ruta string, filas int) metadata {
		t.Helper()
		codigo, r := solicitar(t, http.MethodGet, ruta, "")
		var lista []interface{}
		var m metadata
		_ = json.Unmarshal(r.Data, &lista)
		if err := json.Unmarshal(r.Metadata, &m); codigo != http.StatusOK || err != nil || len(lista) != filas {
			t.Fatalf("GET %s: %d %s %s", ruta, codigo, r.Data, r.Metadata)
		}
		return m
	}
	filtro := fmt.Sprintf("/v1/contratos-generales?query=UnidadEjecutoraId:%d", unidad)
	if m := pedir(filtro+"&limit=2", 2); m != (metadata{3, 2, 0, 1, 2, true, false}) {
		t.Fatalf("primera página: %+v", m)
	}
	if m := pedir(filtro+"&limit=2&offset=2", 1); m != (metadata{3, 2, 2, 2, 2, false, true}) {
		t.Fatalf("segunda página: %+v", m)
	}
	if m := pedir(filtro+"&limit=0", 3); m != (metadata{3, 0, 0, 1, 1, false, false}) {
		t.Fatalf("limit=0: %+v", m)
	}
	// El total también cuenta con filtros sobre la relación.
	crear(t, "/v1/estados-contrato", fmt.Sprintf(`{"contrato_general_id":{"id":%d},"estado_parametro_id":5,"usuario_id":1}`, contratos[0]))
	if m := pedir(fmt.Sprintf("/v1/estados-contrato?query=Actual:true,ContratoGeneralId.UnidadEjecutoraId:%d", unidad), 1); m.Total != 1 {
		t.Fatalf("total con filtro sobre la relación: %+v", m)
	}
}

func TestContratoGeneralFiltroPorVariasDependencias(t *testing.T) {
	conectar(t)
	base := int(time.Now().UnixNano() % 1_000_000_000)
	depA, depB, depC := base, base+1, base+2
	supervisor := func(contrato, dependencia int, activo bool) {
		crear(t, "/v1/supervisores", fmt.Sprintf(`{"contrato_general_id":{"id":%d},"dependencia_id":%d,"activo":%t}`, contrato, dependencia, activo))
	}
	contrato := func() int {
		return crear(t, "/v1/contratos-generales", `{"unidad_ejecutora_id":1,"vigencia_id":2026}`)
	}
	soloA, soloB, ambas, inactivo, repetida := contrato(), contrato(), contrato(), contrato(), contrato()
	supervisor(soloA, depA, true)
	supervisor(soloB, depB, true)
	supervisor(ambas, depA, true)
	supervisor(ambas, depB, true)
	supervisor(inactivo, depA, false)
	supervisor(inactivo, depC, true)
	supervisor(repetida, depB, true)
	supervisor(repetida, depB, true)

	consultar := func(t *testing.T, parametros string) ([]int, int) {
		t.Helper()
		codigo, r := solicitar(t, http.MethodGet, "/v1/contratos-generales?"+parametros, "")
		if codigo != http.StatusOK {
			t.Fatalf("%s: se esperaba 200, llegó %d %s", parametros, codigo, r.Message)
		}
		var lista []struct{ Id int }
		if err := json.Unmarshal(r.Data, &lista); err != nil {
			t.Fatalf("Data no es una lista JSON válida: %v; %s", err, r.Data)
		}
		var meta struct{ Total int }
		_ = json.Unmarshal(r.Metadata, &meta)
		ids := []int{}
		for _, c := range lista {
			ids = append(ids, c.Id)
		}
		return ids, meta.Total
	}
	filtro := func(valores string) string {
		return url.QueryEscape("supervisores.dependencia_id__in:" + valores + ",supervisores.activo:true")
	}

	tests := []struct {
		name     string
		valores  string
		esperado []int
	}{
		{name: "un valor", valores: fmt.Sprint(depA), esperado: []int{soloA, ambas}},
		{name: "varios valores", valores: fmt.Sprintf("%d|%d", depA, depB), esperado: []int{soloA, soloB, ambas, repetida}},
		{name: "ninguno coincide", valores: fmt.Sprintf("%d|%d", base+8, base+9), esperado: []int{}},
		{name: "supervisor inactivo", valores: fmt.Sprint(depC), esperado: []int{inactivo}},
		{name: "dos supervisores de la misma dependencia", valores: fmt.Sprint(depB), esperado: []int{soloB, ambas, repetida}},
	}
	for _, tt := range tests {
		for _, extra := range []string{"", "&fields=Id,VigenciaId", "&fields=VigenciaId&include=supervisores"} {
			t.Run(tt.name+extra, func(t *testing.T) {
				ids, total := consultar(t, "query="+filtro(tt.valores)+"&sortby=id&order=asc"+extra)
				if !slices.Equal(ids, tt.esperado) || total != len(tt.esperado) {
					t.Fatalf("se esperaba %v, llegó %v con total %d", tt.esperado, ids, total)
				}
			})
		}
	}

	t.Run("paginación", func(t *testing.T) {
		valores := fmt.Sprintf("%d|%d", depA, depB)
		vistos := []int{}
		for offset := 0; offset < 4; offset += 2 {
			ids, total := consultar(t, fmt.Sprintf("query=%s&sortby=id&order=asc&limit=2&offset=%d", filtro(valores), offset))
			if len(ids) != 2 || total != 4 {
				t.Fatalf("offset %d: llegó %v con total %d", offset, ids, total)
			}
			vistos = append(vistos, ids...)
		}
		if !slices.Equal(vistos, []int{soloA, soloB, ambas, repetida}) {
			t.Fatalf("las páginas repiten u omiten contratos: %v", vistos)
		}
	})

	t.Run("junto con un campo propio y otra relación", func(t *testing.T) {
		crear(t, "/v1/estados-contrato", fmt.Sprintf(`{"contrato_general_id":{"id":%d},"estado_parametro_id":3,"usuario_id":1}`, ambas))
		query := filtro(fmt.Sprintf("%d|%d", depA, depB)) + url.QueryEscape(",unidad_ejecutora_id:1,estados.estado_parametro_id:3,estados.actual:true")
		if ids, total := consultar(t, "query="+query); !slices.Equal(ids, []int{ambas}) || total != 1 {
			t.Fatalf("se esperaba solo %d, llegó %v con total %d", ambas, ids, total)
		}
	})

	t.Run("campo propio con varios valores", func(t *testing.T) {
		ids, total := consultar(t, "query="+url.QueryEscape(fmt.Sprintf("id__in:%d|%d", soloA, soloB))+"&sortby=id&order=asc")
		if !slices.Equal(ids, []int{soloA, soloB}) || total != 2 {
			t.Fatalf("llegó %v con total %d", ids, total)
		}
	})

	t.Run("sin __in conserva el resultado", func(t *testing.T) {
		ids, total := consultar(t, "query="+url.QueryEscape(fmt.Sprintf("supervisores.dependencia_id:%d", depB))+"&sortby=id&order=asc")
		if !slices.Equal(ids, []int{soloB, ambas, repetida, repetida}) || total != 4 {
			t.Fatalf("llegó %v con total %d", ids, total)
		}
	})

	for _, valores := range []string{"", "|", fmt.Sprintf("%d|", depA), fmt.Sprintf("%d|abc", depA)} {
		t.Run("valor inválido "+valores, func(t *testing.T) {
			esperar(t, http.MethodGet, "/v1/contratos-generales?query="+filtro(valores), "", http.StatusBadRequest)
		})
	}
}
