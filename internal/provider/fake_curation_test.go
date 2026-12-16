package provider

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
)

// fakeCurationState holds the fake's column models, uploads and curation
// tasks.
type fakeCurationState struct {
	columns    map[string]map[string]interface{} // column model ID -> model
	columnKeys map[string]string                 // model JSON without ID -> ID
	uploads    map[string]*fakeUpload
	files      map[string][]byte                 // file handle ID -> content
	tasks      map[string]map[string]interface{} // task ID -> task
}

type fakeUpload struct {
	contentType string
	md5Hex      string
	size        int
	parts       map[int][]byte
	added       map[int]bool
	state       string
	fileHandle  string
}

// fakeDefaultViewColumns are the default entity view columns, in Synapse's
// order. The dataFile* columns are only included when the FILE bit is set.
var fakeDefaultViewColumns = []map[string]interface{}{
	{"name": "id", "columnType": "ENTITYID"},
	{"name": "name", "columnType": "STRING", "maximumSize": 256},
	{"name": "createdOn", "columnType": "DATE"},
	{"name": "createdBy", "columnType": "USERID"},
	{"name": "etag", "columnType": "STRING", "maximumSize": 36},
	{"name": "type", "columnType": "STRING", "maximumSize": 20},
	{"name": "currentVersion", "columnType": "INTEGER"},
	{"name": "parentId", "columnType": "ENTITYID"},
	{"name": "benefactorId", "columnType": "ENTITYID"},
	{"name": "projectId", "columnType": "ENTITYID"},
	{"name": "modifiedOn", "columnType": "DATE"},
	{"name": "modifiedBy", "columnType": "USERID"},
}

var fakeDefaultFileColumns = []map[string]interface{}{
	{"name": "dataFileHandleId", "columnType": "FILEHANDLEID"},
	{"name": "dataFileSizeBytes", "columnType": "INTEGER"},
	{"name": "dataFileMD5Hex", "columnType": "STRING", "maximumSize": 100},
	{"name": "dataFileConcreteType", "columnType": "STRING", "maximumSize": 65},
	{"name": "dataFileBucket", "columnType": "STRING", "maximumSize": 100},
	{"name": "dataFileKey", "columnType": "STRING", "maximumSize": 700},
	{"name": "dataFileName", "columnType": "STRING", "maximumSize": 256},
}

// storeColumn returns the ID of an identical stored column model, or stores
// the model under a new ID. Like Synapse, column models are immutable and
// shared.
func (f *fakeSynapse) storeColumn(model map[string]interface{}) map[string]interface{} {
	m := copyFields(model)
	delete(m, "id")
	key, _ := json.Marshal(m) // map keys marshal sorted
	if id, ok := f.curation.columnKeys[string(key)]; ok {
		return f.curation.columns[id]
	}
	id := strconv.FormatInt(f.newID(), 10)
	m["id"] = id
	f.curation.columns[id] = m
	f.curation.columnKeys[string(key)] = id
	return m
}

// FileContent returns the content of an uploaded file handle, for test checks.
func (f *fakeSynapse) FileContent(fileHandleID string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.curation.files[fileHandleID]
	return b, ok
}

// CurationTask returns a copy of a stored curation task, for test checks.
func (f *fakeSynapse) CurationTask(id string) (map[string]interface{}, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.curation.tasks[id]
	if !ok {
		return nil, false
	}
	return copyFields(t), true
}

// CurationTaskIDs returns the IDs of the stored curation tasks.
func (f *fakeSynapse) CurationTaskIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []string
	for id := range f.curation.tasks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// AddCurationTask stores a curation task directly, as if created outside
// Terraform, and returns its ID.
func (f *fakeSynapse) AddCurationTask(task map[string]interface{}) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := f.newID()
	t := copyFields(task)
	t["taskId"] = id
	t["etag"] = f.newEtag()
	t["createdOn"], t["modifiedOn"] = fakeTimestamp, fakeTimestamp
	t["createdBy"], t["modifiedBy"] = fakeUserID, fakeUserID
	f.curation.tasks[strconv.FormatInt(id, 10)] = t
	return strconv.FormatInt(id, 10)
}

// ViewColumnTypes returns the column types of a view's columns, by name.
func (f *fakeSynapse) ViewColumnTypes(viewID string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	types := map[string]string{}
	e := f.entities[viewID]
	ids, _ := e["columnIds"].([]interface{})
	for _, id := range ids {
		if col, ok := f.curation.columns[fmt.Sprint(id)]; ok {
			types[fieldString(col, "name")] = fieldString(col, "columnType")
		}
	}
	return types
}

func (f *fakeSynapse) validateTaskProperties(task map[string]interface{}) string {
	props, _ := task["taskProperties"].(map[string]interface{})
	if props == nil {
		return "taskProperties is required"
	}
	exists := func(key string) bool {
		_, ok := f.entities[fieldString(props, key)]
		return ok
	}
	switch fieldString(props, "concreteType") {
	case synapse.FileBasedMetadataTaskType:
		if !exists("uploadFolderId") || !exists("fileViewId") {
			return "uploadFolderId and fileViewId must be existing entities"
		}
		if _, ok := props["recordSetId"]; ok {
			return "recordSetId is not a property of a file-based task"
		}
	case synapse.RecordBasedMetadataTaskType:
		if !exists("recordSetId") {
			return "recordSetId must be an existing entity"
		}
		if _, ok := props["uploadFolderId"]; ok {
			return "uploadFolderId is not a property of a record-based task"
		}
	default:
		return "unknown taskProperties concreteType " + fieldString(props, "concreteType")
	}
	switch mode := fieldString(props, "suggestedAuthorizationMode"); mode {
	case "", "SESSION_OWNER", "SOURCE_BENEFACTOR":
	default:
		return "unknown suggestedAuthorizationMode " + mode
	}
	return ""
}

func (f *fakeSynapse) registerCuration(mux *http.ServeMux) {
	f.curation = &fakeCurationState{
		columns:    map[string]map[string]interface{}{},
		columnKeys: map[string]string{},
		uploads:    map[string]*fakeUpload{},
		files:      map[string][]byte{},
		tasks:      map[string]map[string]interface{}{},
	}
	s := f.curation

	// ── columns ──────────────────────────────────────────────────────────────

	mux.HandleFunc("POST /repo/v1/column/batch", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ConcreteType string                   `json:"concreteType"`
			List         []map[string]interface{} `json:"list"`
		}
		if !decodeFake(w, r, &req) {
			return
		}
		if req.ConcreteType != "org.sagebionetworks.repo.model.ListWrapper" {
			writeFakeError(w, http.StatusBadRequest, "concreteType must be ListWrapper")
			return
		}
		out := make([]map[string]interface{}, 0, len(req.List))
		for _, col := range req.List {
			// Like Synapse, decode each element by its own concreteType.
			if fieldString(col, "concreteType") != "org.sagebionetworks.repo.model.table.ColumnModel" {
				writeFakeError(w, http.StatusBadRequest, `JSONObject["concreteType"] not found.`)
				return
			}
			if fieldString(col, "name") == "" || fieldString(col, "columnType") == "" {
				writeFakeError(w, http.StatusBadRequest, "column models need a name and a columnType")
				return
			}
			out = append(out, f.storeColumn(col))
		}
		writeFakeJSON(w, http.StatusCreated, map[string]interface{}{
			"concreteType": "org.sagebionetworks.repo.model.ListWrapper",
			"list":         out,
		})
	})

	mux.HandleFunc("GET /repo/v1/column/{id}", func(w http.ResponseWriter, r *http.Request) {
		col, ok := s.columns[r.PathValue("id")]
		if !ok {
			writeFakeError(w, http.StatusNotFound, "column model does not exist")
			return
		}
		writeFakeJSON(w, http.StatusOK, col)
	})

	mux.HandleFunc("GET /repo/v1/column/tableview/defaults", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("viewEntityType") != "entityview" {
			writeFakeError(w, http.StatusBadRequest, "viewEntityType must be entityview")
			return
		}
		mask, err := strconv.ParseInt(r.URL.Query().Get("viewTypeMask"), 10, 64)
		if err != nil || mask <= 0 {
			writeFakeError(w, http.StatusBadRequest, "viewTypeMask must be a positive integer")
			return
		}
		defaults := append([]map[string]interface{}(nil), fakeDefaultViewColumns...)
		if mask&synapse.ViewTypeMasks["FILE"] != 0 {
			defaults = append(defaults, fakeDefaultFileColumns...)
		}
		list := make([]map[string]interface{}, len(defaults))
		for i, d := range defaults {
			list[i] = f.storeColumn(d)
		}
		writeFakeJSON(w, http.StatusOK, map[string]interface{}{
			"concreteType": "org.sagebionetworks.repo.model.ListWrapper",
			"list":         list,
		})
	})

	mux.HandleFunc("GET /repo/v1/entity/{id}/column", func(w http.ResponseWriter, r *http.Request) {
		e, ok := f.entities[r.PathValue("id")]
		if !ok {
			writeFakeError(w, http.StatusNotFound, "entity does not exist")
			return
		}
		ids, _ := e["columnIds"].([]interface{})
		results := make([]map[string]interface{}, 0, len(ids))
		for _, id := range ids {
			col, ok := s.columns[fmt.Sprint(id)]
			if !ok {
				writeFakeError(w, http.StatusInternalServerError, fmt.Sprintf("column %v does not exist", id))
				return
			}
			results = append(results, col)
		}
		writeFakeJSON(w, http.StatusOK, map[string]interface{}{"results": results, "totalNumberOfResults": len(results)})
	})

	// ── multipart uploads ────────────────────────────────────────────────────

	status := func(id string, u *fakeUpload) map[string]interface{} {
		st := map[string]interface{}{"uploadId": id, "state": u.state, "partsState": "0", "startedBy": fakeUserID}
		if u.fileHandle != "" {
			st["resultFileHandleId"] = u.fileHandle
			st["partsState"] = "1"
		}
		return st
	}

	mux.HandleFunc("POST /file/v1/file/multipart", func(w http.ResponseWriter, r *http.Request) {
		var req map[string]interface{}
		if !decodeFake(w, r, &req) {
			return
		}
		if fieldString(req, "concreteType") != "org.sagebionetworks.repo.model.file.MultipartUploadRequest" {
			writeFakeError(w, http.StatusBadRequest, "wrong concreteType")
			return
		}
		partSize, _ := req["partSizeBytes"].(float64)
		size, _ := req["fileSizeBytes"].(float64)
		if fieldString(req, "fileName") == "" || fieldString(req, "contentMD5Hex") == "" || size <= 0 {
			writeFakeError(w, http.StatusBadRequest, "fileName, contentMD5Hex and fileSizeBytes are required")
			return
		}
		if partSize < 5*1024*1024 {
			writeFakeError(w, http.StatusBadRequest, "partSizeBytes must be at least 5 MiB")
			return
		}
		id := strconv.FormatInt(f.newID(), 10)
		u := &fakeUpload{
			contentType: fieldString(req, "contentType"),
			md5Hex:      fieldString(req, "contentMD5Hex"),
			size:        int(size),
			parts:       map[int][]byte{},
			added:       map[int]bool{},
			state:       "UPLOADING",
		}
		s.uploads[id] = u
		writeFakeJSON(w, http.StatusCreated, status(id, u))
	})

	mux.HandleFunc("POST /file/v1/file/multipart/{uploadId}/presigned/url/batch", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("uploadId")
		u, ok := s.uploads[id]
		if !ok {
			writeFakeError(w, http.StatusNotFound, "upload does not exist")
			return
		}
		var req struct {
			UploadID    string `json:"uploadId"`
			PartNumbers []int  `json:"partNumbers"`
		}
		if !decodeFake(w, r, &req) {
			return
		}
		if req.UploadID != id {
			writeFakeError(w, http.StatusBadRequest, "uploadId must match the URL")
			return
		}
		var urls []map[string]interface{}
		for _, n := range req.PartNumbers {
			urls = append(urls, map[string]interface{}{
				"partNumber":         n,
				"uploadPresignedUrl": fmt.Sprintf("%s/storage/%s/%d", f.srv.URL, id, n),
				"signedHeaders":      map[string]string{"Content-Type": u.contentType},
			})
		}
		writeFakeJSON(w, http.StatusOK, map[string]interface{}{"partPresignedUrls": urls})
	})

	mux.HandleFunc("PUT /storage/{uploadId}/{part}", func(w http.ResponseWriter, r *http.Request) {
		u, ok := s.uploads[r.PathValue("uploadId")]
		part, err := strconv.Atoi(r.PathValue("part"))
		if !ok || err != nil {
			writeFakeError(w, http.StatusNotFound, "no such upload part")
			return
		}
		// A presigned URL carries its own signature; storage rejects any other
		// authorization, and the signed headers must be sent as signed.
		if r.Header.Get("Authorization") != "" {
			writeFakeError(w, http.StatusBadRequest, "presigned requests must not carry an Authorization header")
			return
		}
		if r.Header.Get("Content-Type") != u.contentType {
			writeFakeError(w, http.StatusForbidden, "signed Content-Type header does not match")
			return
		}
		body, _ := io.ReadAll(r.Body)
		u.parts[part] = body
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("PUT /file/v1/file/multipart/{uploadId}/add/{part}", func(w http.ResponseWriter, r *http.Request) {
		u, ok := s.uploads[r.PathValue("uploadId")]
		part, err := strconv.Atoi(r.PathValue("part"))
		if !ok || err != nil {
			writeFakeError(w, http.StatusNotFound, "no such upload part")
			return
		}
		data, uploaded := u.parts[part]
		sum := md5.Sum(data)
		if !uploaded || hex.EncodeToString(sum[:]) != r.URL.Query().Get("partMD5Hex") {
			writeFakeJSON(w, http.StatusOK, map[string]string{"addPartState": "ADD_FAILED", "errorMessage": "part MD5 does not match"})
			return
		}
		u.added[part] = true
		writeFakeJSON(w, http.StatusOK, map[string]string{"addPartState": "ADD_SUCCESS"})
	})

	mux.HandleFunc("PUT /file/v1/file/multipart/{uploadId}/complete", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("uploadId")
		u, ok := s.uploads[id]
		if !ok {
			writeFakeError(w, http.StatusNotFound, "upload does not exist")
			return
		}
		if u.state != "COMPLETED" {
			var content []byte
			for n := 1; n <= len(u.parts); n++ {
				if !u.added[n] {
					writeFakeError(w, http.StatusBadRequest, fmt.Sprintf("part %d was not added", n))
					return
				}
				content = append(content, u.parts[n]...)
			}
			sum := md5.Sum(content)
			if len(content) != u.size || hex.EncodeToString(sum[:]) != u.md5Hex {
				writeFakeError(w, http.StatusBadRequest, "uploaded content does not match fileSizeBytes and contentMD5Hex")
				return
			}
			u.state = "COMPLETED"
			u.fileHandle = strconv.FormatInt(f.newID(), 10)
			s.files[u.fileHandle] = content
		}
		writeFakeJSON(w, http.StatusOK, status(id, u))
	})

	// ── curation tasks ───────────────────────────────────────────────────────

	mux.HandleFunc("POST /repo/v1/curation/task", func(w http.ResponseWriter, r *http.Request) {
		var task map[string]interface{}
		if !decodeFake(w, r, &task) {
			return
		}
		projectID, dataType := fieldString(task, "projectId"), fieldString(task, "dataType")
		if p, ok := f.entities[projectID]; !ok || fieldString(p, "concreteType") != synapse.ProjectConcreteType {
			writeFakeError(w, http.StatusBadRequest, "projectId must be an existing project")
			return
		}
		if dataType == "" {
			writeFakeError(w, http.StatusBadRequest, "dataType is required")
			return
		}
		for _, t := range s.tasks {
			if fieldString(t, "projectId") == projectID && fieldString(t, "dataType") == dataType {
				writeFakeError(w, http.StatusConflict, "a curation task for "+dataType+" already exists in "+projectID)
				return
			}
		}
		if reason := f.validateTaskProperties(task); reason != "" {
			writeFakeError(w, http.StatusBadRequest, reason)
			return
		}
		id := f.newID()
		task["taskId"] = id
		task["etag"] = f.newEtag()
		task["createdOn"], task["modifiedOn"] = fakeTimestamp, fakeTimestamp
		task["createdBy"], task["modifiedBy"] = fakeUserID, fakeUserID
		s.tasks[strconv.FormatInt(id, 10)] = task
		writeFakeJSON(w, http.StatusCreated, task)
	})

	mux.HandleFunc("GET /repo/v1/curation/task/{id}", func(w http.ResponseWriter, r *http.Request) {
		t, ok := s.tasks[r.PathValue("id")]
		if !ok {
			writeFakeError(w, http.StatusNotFound, "curation task does not exist")
			return
		}
		writeFakeJSON(w, http.StatusOK, t)
	})

	mux.HandleFunc("PUT /repo/v1/curation/task/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		old, ok := s.tasks[id]
		if !ok {
			writeFakeError(w, http.StatusNotFound, "curation task does not exist")
			return
		}
		var task map[string]interface{}
		if !decodeFake(w, r, &task) {
			return
		}
		switch {
		case fieldString(task, "etag") != fieldString(old, "etag"):
			writeFakeError(w, http.StatusPreconditionFailed, "etag mismatch")
			return
		case fieldString(task, "taskId") != id:
			writeFakeError(w, http.StatusBadRequest, "taskId must match the URL")
			return
		case fieldString(task, "dataType") != fieldString(old, "dataType") || fieldString(task, "projectId") != fieldString(old, "projectId"):
			writeFakeError(w, http.StatusBadRequest, "dataType and projectId cannot change")
			return
		}
		if reason := f.validateTaskProperties(task); reason != "" {
			writeFakeError(w, http.StatusBadRequest, reason)
			return
		}
		task["taskId"] = old["taskId"]
		task["etag"] = f.newEtag()
		task["createdOn"], task["createdBy"] = old["createdOn"], old["createdBy"]
		task["modifiedOn"], task["modifiedBy"] = fakeTimestamp, fakeUserID
		s.tasks[id] = task
		writeFakeJSON(w, http.StatusOK, task)
	})

	mux.HandleFunc("DELETE /repo/v1/curation/task/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, ok := s.tasks[id]; !ok {
			writeFakeError(w, http.StatusNotFound, "curation task does not exist")
			return
		}
		delete(s.tasks, id)
		w.WriteHeader(http.StatusOK)
	})

	// Pages of two tasks, so callers must follow nextPageToken.
	mux.HandleFunc("POST /repo/v1/curation/task/list", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ProjectID     string `json:"projectId"`
			NextPageToken string `json:"nextPageToken"`
		}
		if !decodeFake(w, r, &req) {
			return
		}
		var matching []string
		for id, t := range s.tasks {
			if fieldString(t, "projectId") == req.ProjectID {
				matching = append(matching, id)
			}
		}
		sort.Strings(matching)
		start, _ := strconv.Atoi(req.NextPageToken)
		end := start + 2
		if end > len(matching) {
			end = len(matching)
		}
		page := []map[string]interface{}{}
		for _, id := range matching[min(start, len(matching)):end] {
			page = append(page, s.tasks[id])
		}
		resp := map[string]interface{}{"page": page}
		if end < len(matching) {
			resp["nextPageToken"] = strconv.Itoa(end)
		}
		writeFakeJSON(w, http.StatusOK, resp)
	})
}
