# MCP en Yara

Yara expone un servidor MCP (Model Context Protocol) embebido en el mismo
binario, para que agentes externos (Zed, Claude Code, Cursor) trabajen sobre
tu biblioteca: consultar novelas y capítulos, ver jobs y sus fallos, crear
jobs de traducción/refinamiento y editar glosario y metadatos.

- **Endpoint:** `POST /mcp` (Streamable HTTP, modo *stateless*, respuestas JSON).
- **Credencial:** token personal MCP (`Authorization: Bearer <token>`), creado
  desde **Ajustes → Tokens MCP**. La cookie de sesión web no sirve aquí.
- **Alcance:** cada token es `read` (solo lectura) o `write` (lectura y
  escritura). Sin alcance de escritura, las tools de escritura ni aparecen.

El diseño y las decisiones están en [`docs/mcp-plan.md`](./mcp-plan.md).

## Tokens

| Propiedad | Valor |
|---|---|
| Vida | 90 días (al caducar hay que crear uno nuevo) |
| Almacenamiento | Solo el hash SHA-256; el texto plano se muestra **una vez**, al crear |
| Revocación | Inmediata desde Ajustes o `DELETE /api/v1/mcp-tokens/{id}` |
| Revocación automática | Al cambiar la contraseña, al restablecerla y al bloquear la cuenta |
| Límite | 30 ráfaga / 60 llamadas por minuto por usuario (429 + `Retry-After`) |

Crear y listar tokens es una API REST normal (`/api/v1/mcp-tokens`, sesión de
usuario); el endpoint `/mcp` solo acepta el token MCP.

## Conectar un cliente

Zed (`settings.json`):

```json
{
  "context_servers": {
    "yara": {
      "url": "https://novels.example.com/mcp",
      "headers": { "Authorization": "Bearer <tu-token>" }
    }
  }
}
```

Cualquier cliente compatible con Streamable HTTP remoto necesita la misma
URL y la cabecera `Authorization: Bearer …`. Sin token válido, el endpoint
responde `401` antes de hablar el protocolo.

## Tools (42)

Todas llevan prefijo `yara_`. Las anotaciones (`readOnlyHint`,
`destructiveHint`, `idempotentHint`, `openWorldHint`) describen el
comportamiento para que el cliente pida confirmación en las destructivas;
la seguridad real es el alcance del token, verificado también en cada llamada.

### Lectura (`read`)

- Biblioteca: `yara_list_novels`, `yara_list_tags`, `yara_list_authors`,
  `yara_list_series`, `yara_get_novel`, `yara_get_novel_stats`,
  `yara_get_novel_chapters`, `yara_get_chapter`, `yara_search_chapters`,
  `yara_search_library`, `yara_get_reading_progress`, `yara_list_novel_epubs`,
  `yara_preview_chapter_cleanup`, `yara_get_glossary`.
- Jobs: `yara_get_active_jobs`, `yara_get_novel_jobs`, `yara_get_job`,
  `yara_get_failed_jobs`.
- Cómics: `yara_list_comics`, `yara_get_comic`, `yara_get_comic_chapters`,
  `yara_get_comic_jobs`.
- Con acceso a la web (`openWorldHint`): `yara_check_novel_updates`,
  `yara_check_comic_updates` (re-consultan el TOC del sitio origen).

### Escritura (`write`)

- Jobs: `yara_create_job`, `yara_cancel_job`, `yara_retry_job`,
  `yara_delete_job`.
- Contenido: `yara_update_novel`, `yara_update_chapter`,
  `yara_set_chapter_status`, `yara_set_chapter_excluded`,
  `yara_bulk_set_chapter_status`, `yara_bulk_set_chapter_excluded`,
  `yara_reindex_chapters`, `yara_move_chapter`, `yara_update_glossary`,
  `yara_generate_glossary`, `yara_update_novel_from_url`,
  `yara_set_reading_progress`, `yara_build_epub`,
  `yara_translate_novel_description` (esta última no guarda nada, pero gasta
  créditos del proveedor IA: por eso exige escritura).

### Jobs fallidos y detalle

- `yara_get_failed_jobs` lista los fallidos de novelas y cómics que siguen
  visibles hasta borrarlos (la lista `attention` del drawer). Los cancelados
  son decisiones del usuario, no fallos, y nunca aparecen aquí.
- `yara_get_job` muestra el detalle de un job: `errorCode`, `errorPhase`,
  `errorMessage` completo y `failures[]` por capítulo
  (`chapterOrder`, `title`, `url`, `error`), paginado con
  `failureOffset`/`failureLimit` (+ `failuresTotal`).
- `yara_delete_job` borra un job terminado (los fallidos permanecen hasta
  que se borran); uno activo debe cancelarse primero.

### Respuestas

- Las tools core (`yara_list_novels`, `yara_get_novel`, `yara_get_chapter`,
  `yara_get_active_jobs`, `yara_get_failed_jobs`, `yara_get_novel_jobs`,
  `yara_get_job`, `yara_create_job`, `yara_list_comics`, `yara_get_comic`)
  declaran `outputSchema` y devuelven además `structuredContent`; el resto
  devuelve JSON en el contenido de texto. `yara_list_novels`/`yara_get_novel`
  y las de cómics incluyen `hasCover` (false = sin portada almacenada; se
  muestra la de defecto).
- Los listados devuelven `{items, count}` o `{jobs, total}` según la tool;
  `yara_get_chapter` pagina por líneas (`startLine`/`lineCount`,
  `totalLines`, `nextStartLine`).
- Los errores de tool vuelven con `isError: true` y un mensaje accionable
  (siguiente paso sugerido), no como error de protocolo.
- Los jobs son asíncronos: `yara_create_job` devuelve el `jobId` al instante.
  Consulta el progreso con `yara_get_active_jobs`/`yara_get_job` con backoff;
  no hagas polling en bucle.

### Nunca expuestas

Sin alcance posible: claves de proveedores IA, ajustes globales, backup,
gestión de usuarios, tokens de browser-worker y `query_library` (SQL
arbitrario del chat interno). Tampoco existen en MCP las tools terminales
del chat interno (`ask_user`, `propose_cleanup`): un agente externo pregunta
en su propio chat, y la confirmación de tools destructivas la pide el host
con las anotaciones.

## Seguridad

- El token se guarda hasheado (SHA-256), caduca a los 90 días y falla cerrado
  si el registro no tiene caducidad. El dueño bloqueado no valida.
- Cada llamada queda auditada en el log del servidor con usuario, token y
  tool (nunca argumentos ni contenido de capítulos).
- El endpoint exige Bearer en cada petición; la protección anti
  DNS-rebinding automática del SDK está desactivada porque tras cloudflared
  el peer es loopback con Host público — el token obligatorio es la barrera.
- Rate limit por usuario (ver tabla de tokens). Los errores internos van al
  log; al cliente solo llega el mensaje accionable de la tool.

## Evaluaciones

`internal/api/testdata/mcp-eval/evaluation.xml` contiene 10 preguntas
read-only sobre una biblioteca sintética determinista (sin datos reales).
El test `TestMcpEvaluationFixtureDerivable` siembra esa biblioteca y
comprueba que cada respuesta es derivable llamando a las tools.

Para correrlas con un LLM real: levanta el servidor con una instancia de
prueba, crea un token `read`, conecta el MCP Inspector
(`npx @modelcontextprotocol/inspector`, transporte Streamable HTTP, URL
`http://127.0.0.1:5176/mcp`, cabecera `Authorization: Bearer …`) y pide al
agente que responda las preguntas del XML usando solo las tools de Yara.

## Fuera de alcance (v1)

Resources (`yara://…`), prompts MCP, notificaciones al terminar un job
(requieren modo stateful), elicitation (preguntas estructuradas del servidor
al usuario), OAuth 2.1 y transporte stdio. Ver `docs/mcp-plan.md`.
