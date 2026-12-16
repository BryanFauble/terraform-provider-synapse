package synapse

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"strings"
)

// ── Record sets ──────────────────────────────────────────────────────────────

// RecordSetColumns returns the columns of a new record set's CSV, as the
// curator extension's create_record_based_metadata_task builds them: the
// upsert keys, then column_order, then the remaining schema properties.
func RecordSetColumns(schemaBody []byte, upsertKeys, columnOrder []string) ([]string, error) {
	if len(upsertKeys) == 0 {
		return nil, fmt.Errorf("upsert_keys must name at least one column")
	}
	properties, err := SchemaPropertyNames(schemaBody)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, p := range properties {
		have[p] = true
	}
	var missing []string
	for _, k := range upsertKeys {
		if !have[k] {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("upsert_keys %s are not properties of the schema; upsert keys identify each row and must be columns defined in the schema",
			strings.Join(missing, ", "))
	}
	return ResolveColumnOrder(properties, upsertKeys, columnOrder)
}

// CreateRecordSet creates a record set whose CSV holds only a header row with
// the given columns.
func (c *Client) CreateRecordSet(ctx context.Context, name, description, parentID string, upsertKeys, columns []string) (*Entity, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if err := w.Write(columns); err != nil {
		return nil, err
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return nil, err
	}

	storageLocationID, err := c.uploadStorageLocation(ctx, parentID)
	if err != nil {
		return nil, err
	}
	fileHandleID, err := c.UploadFile(ctx, "records.csv", "text/csv", buf.Bytes(), storageLocationID)
	if err != nil {
		return nil, err
	}

	body := map[string]interface{}{
		"concreteType":     RecordSetConcreteType,
		"name":             name,
		"parentId":         parentID,
		"dataFileHandleId": fileHandleID,
		"upsertKey":        upsertKeys,
	}
	if description != "" {
		body["description"] = description
	}
	return c.CreateEntity(ctx, body)
}

// uploadStorageLocation returns the storage location files uploaded into the
// container go to, or 0 for the Synapse default.
func (c *Client) uploadStorageLocation(ctx context.Context, containerID string) (int64, error) {
	dest, err := c.GetUploadDestination(ctx, containerID)
	if err != nil {
		if IsNotFound(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("finding the upload destination of %s: %w", containerID, err)
	}
	if dest.ConcreteType != "" && !multipartUploadDestinations[dest.ConcreteType] {
		return 0, fmt.Errorf("the upload destination of %s is %s, which this provider cannot upload to", containerID, dest.ConcreteType)
	}
	if dest.StorageLocationID == "" {
		return 0, nil
	}
	return dest.StorageLocationID.Int64()
}

// ── Schema views ─────────────────────────────────────────────────────────────

// SchemaViewColumns merges the columns made from a schema's properties with
// the default view columns (a default replaces a schema column of the same
// name in place) and orders them: name and id first, then columnOrder, then
// the rest in their existing order.
func SchemaViewColumns(schemaColumns, defaultColumns []ColumnModel, columnOrder []string) ([]ColumnModel, error) {
	var cols []ColumnModel
	index := map[string]int{}
	for _, group := range [][]ColumnModel{schemaColumns, defaultColumns} {
		for _, col := range group {
			if i, ok := index[col.Name()]; ok {
				cols[i] = col
				continue
			}
			index[col.Name()] = len(cols)
			cols = append(cols, col)
		}
	}
	names := make([]string, len(cols))
	for i, col := range cols {
		names[i] = col.Name()
	}
	var pinned []string
	for _, p := range []string{"name", "id"} {
		if _, ok := index[p]; ok {
			pinned = append(pinned, p)
		}
	}
	order, err := ResolveColumnOrder(names, pinned, columnOrder)
	if err != nil {
		return nil, err
	}
	out := make([]ColumnModel, len(order))
	for i, name := range order {
		out[i] = cols[index[name]]
	}
	return out, nil
}

// CreateSchemaView creates an entity view of a container with one column per
// property of schemaBody plus the default view columns, as the curator
// extension's create_file_based_metadata_task does. It returns the view and
// its column names in order.
func (c *Client) CreateSchemaView(ctx context.Context, name, parentID string, viewTypeMask int64, schemaBody []byte, columnOrder []string) (*Entity, []string, error) {
	schemaColumns, err := ColumnsFromSchema(schemaBody)
	if err != nil {
		return nil, nil, err
	}
	defaults, err := c.GetDefaultViewColumns(ctx, viewTypeMask)
	if err != nil {
		return nil, nil, fmt.Errorf("getting default view columns: %w", err)
	}
	columns, err := SchemaViewColumns(schemaColumns, defaults, columnOrder)
	if err != nil {
		return nil, nil, err
	}
	created, err := c.CreateColumnModels(ctx, columns)
	if err != nil {
		return nil, nil, err
	}
	ids := make([]string, len(created))
	names := make([]string, len(created))
	for i, col := range created {
		ids[i] = col.ID()
		names[i] = col.Name()
	}
	view, err := c.CreateEntity(ctx, map[string]interface{}{
		"concreteType": EntityViewConcreteType,
		"name":         name,
		"parentId":     parentID,
		"columnIds":    ids,
		"scopeIds":     []string{stripSynPrefix(parentID)},
		"viewTypeMask": viewTypeMask,
	})
	if err != nil {
		return nil, nil, err
	}
	return view, names, nil
}

// GetEntityColumnNames returns the names of a table or view's columns, in
// order.
func (c *Client) GetEntityColumnNames(ctx context.Context, id string) ([]string, error) {
	var result struct {
		Results []ColumnModel `json:"results"`
	}
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}/column", asEntityID(id)), nil, &result); err != nil {
		return nil, err
	}
	names := make([]string, len(result.Results))
	for i, col := range result.Results {
		names[i] = col.Name()
	}
	return names, nil
}

// ── Curation tasks ───────────────────────────────────────────────────────────

// Concrete types of curation task properties.
const (
	FileBasedMetadataTaskType   = "org.sagebionetworks.repo.model.curation.metadata.FileBasedMetadataTaskProperties"
	RecordBasedMetadataTaskType = "org.sagebionetworks.repo.model.curation.metadata.RecordBasedMetadataTaskProperties"
)

// CurationTaskProperties are the type-specific properties of a curation task.
type CurationTaskProperties struct {
	ConcreteType               string `json:"concreteType"`
	UploadFolderID             string `json:"uploadFolderId,omitempty"`
	FileViewID                 string `json:"fileViewId,omitempty"`
	RecordSetID                string `json:"recordSetId,omitempty"`
	SuggestedAuthorizationMode string `json:"suggestedAuthorizationMode,omitempty"`
}

// CurationTask tells data contributors how data of one type should be added
// to a project and curated.
type CurationTask struct {
	TaskID              FlexString              `json:"taskId,omitempty"`
	DataType            string                  `json:"dataType"`
	ProjectID           string                  `json:"projectId"`
	Instructions        string                  `json:"instructions,omitempty"`
	AssigneePrincipalID FlexString              `json:"assigneePrincipalId,omitempty"`
	TaskProperties      *CurationTaskProperties `json:"taskProperties,omitempty"`
	Etag                string                  `json:"etag,omitempty"`
	CreatedOn           string                  `json:"createdOn,omitempty"`
	ModifiedOn          string                  `json:"modifiedOn,omitempty"`
	CreatedBy           FlexString              `json:"createdBy,omitempty"`
	ModifiedBy          FlexString              `json:"modifiedBy,omitempty"`
}

// CreateCurationTask creates a curation task.
func (c *Client) CreateCurationTask(ctx context.Context, task *CurationTask) (*CurationTask, error) {
	var result CurationTask
	if err := c.do(ctx, http.MethodPost, reqPath("/curation/task"), task, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetCurationTask returns a curation task by ID.
func (c *Client) GetCurationTask(ctx context.Context, id string) (*CurationTask, error) {
	var result CurationTask
	if err := c.do(ctx, http.MethodGet, reqPath("/curation/task/{id}", asNumericID("curation task", id)), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateCurationTask reads the task, lets mutate change its JSON fields, and
// writes it back, keeping fields this provider does not model.
func (c *Client) UpdateCurationTask(ctx context.Context, id string, mutate func(fields map[string]interface{})) (*CurationTask, error) {
	var fields map[string]interface{}
	if err := c.do(ctx, http.MethodGet, reqPath("/curation/task/{id}", asNumericID("curation task", id)), nil, &fields); err != nil {
		return nil, err
	}
	mutate(fields)
	var result CurationTask
	if err := c.do(ctx, http.MethodPut, reqPath("/curation/task/{id}", asNumericID("curation task", id)), fields, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteCurationTask deletes a curation task. The record set or view it
// points at is not deleted.
func (c *Client) DeleteCurationTask(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, reqPath("/curation/task/{id}", asNumericID("curation task", id)), nil, nil)
}

// ListCurationTasks returns every curation task in a project.
func (c *Client) ListCurationTasks(ctx context.Context, projectID string) ([]CurationTask, error) {
	var all []CurationTask
	body := map[string]interface{}{"projectId": projectID}
	for {
		var page struct {
			Page          []CurationTask `json:"page"`
			NextPageToken string         `json:"nextPageToken"`
		}
		if err := c.do(ctx, http.MethodPost, reqPath("/curation/task/list"), body, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Page...)
		if page.NextPageToken == "" {
			return all, nil
		}
		body["nextPageToken"] = page.NextPageToken
	}
}
