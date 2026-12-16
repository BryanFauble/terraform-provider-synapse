package provider

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
)

// fakeSchemaState holds the fake's schema organizations, JSON schemas and
// schema bindings.
type fakeSchemaState struct {
	orgs     map[string]*fakeOrg                    // by name
	schemas  map[string][]byte                      // versioned URI -> body as registered
	versions []string                               // versioned URIs, in registration order
	bindings map[string]map[string]interface{}      // entity ID -> binding
	jobs     map[string]func(w http.ResponseWriter) // async job token -> response
}

type fakeOrg struct {
	ID   string
	Name string
	ACL  *synapse.ACL
}

// forgetEntity drops state tied to a deleted entity, such as its binding.
func (s *fakeSchemaState) forgetEntity(id string) {
	delete(s.bindings, id)
}

// resolve returns the versioned URI a schema URI refers to: itself, or the
// latest version of an unversioned URI.
func (s *fakeSchemaState) resolve(uri string) (string, bool) {
	if _, ok := s.schemas[uri]; ok {
		return uri, true
	}
	for i := len(s.versions) - 1; i >= 0; i-- {
		if strings.HasPrefix(s.versions[i], uri+"-") && strings.Count(s.versions[i], "-") == 2 {
			return s.versions[i], true
		}
	}
	return "", false
}

func (s *fakeSchemaState) deleteVersion(uri string) {
	delete(s.schemas, uri)
	for i, v := range s.versions {
		if v == uri {
			s.versions = append(s.versions[:i], s.versions[i+1:]...)
			return
		}
	}
}

func versionInfo(uri string) map[string]interface{} {
	org, name, version, _ := synapse.ParseSchemaURI(uri)
	return map[string]interface{}{
		"$id":              uri,
		"organizationName": org,
		"schemaName":       name,
		"semanticVersion":  version,
		"versionId":        "1",
		"createdOn":        fakeTimestamp,
		"createdBy":        fakeUserID,
	}
}

// RegisterSchema registers a schema version directly, as if it had been
// registered outside Terraform. The organization is created if needed.
func (f *fakeSynapse) RegisterSchema(uri, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	org, _, _, err := synapse.ParseSchemaURI(uri)
	if err != nil {
		f.t.Fatalf("RegisterSchema: %v", err)
	}
	if _, ok := f.schema.orgs[org]; !ok {
		f.createOrg(org)
	}
	f.schema.schemas[uri] = []byte(body)
	f.schema.versions = append(f.schema.versions, uri)
}

// BindSchema binds a schema to an entity directly, as if outside Terraform.
func (f *fakeSynapse) BindSchema(entityID, uri string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	resolved, ok := f.schema.resolve(uri)
	if !ok {
		f.t.Fatalf("BindSchema: schema %s is not registered", uri)
	}
	f.schema.bindings[entityID] = map[string]interface{}{
		"jsonSchemaVersionInfo":    versionInfo(resolved),
		"objectType":               "entity",
		"enableDerivedAnnotations": false,
		"createdOn":                fakeTimestamp,
		"createdBy":                fakeUserID,
	}
}

// Binding returns the binding of an entity, or nil, for test checks.
func (f *fakeSynapse) Binding(entityID string) map[string]interface{} {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.schema.bindings[entityID]
	if !ok {
		return nil
	}
	return copyFields(b)
}

// SchemaBody returns a registered schema body, or nil, for test checks.
func (f *fakeSynapse) SchemaBody(uri string) []byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.schema.schemas[uri]
}

// OrganizationACL returns a copy of an organization's ACL, or nil.
func (f *fakeSynapse) OrganizationACL(name string) *synapse.ACL {
	f.mu.Lock()
	defer f.mu.Unlock()
	org, ok := f.schema.orgs[name]
	if !ok {
		return nil
	}
	cp := *org.ACL
	cp.ResourceAccess = append([]synapse.ResourceAccess(nil), org.ACL.ResourceAccess...)
	return &cp
}

func (f *fakeSynapse) createOrg(name string) *fakeOrg {
	uid, _ := strconv.ParseInt(fakeUserID, 10, 64)
	id := strconv.FormatInt(f.newID(), 10)
	org := &fakeOrg{ID: id, Name: name, ACL: &synapse.ACL{
		ID:   id,
		Etag: f.newEtag(),
		ResourceAccess: []synapse.ResourceAccess{
			{PrincipalID: uid, AccessType: []string{"CHANGE_PERMISSIONS", "CREATE", "DELETE", "READ", "UPDATE"}},
		},
	}}
	f.schema.orgs[name] = org
	return org
}

func (f *fakeSynapse) orgByID(id string) *fakeOrg {
	for _, o := range f.schema.orgs {
		if o.ID == id {
			return o
		}
	}
	return nil
}

func orgJSON(o *fakeOrg) map[string]interface{} {
	return map[string]interface{}{"id": o.ID, "name": o.Name, "createdOn": fakeTimestamp, "createdBy": fakeUserID}
}

func (f *fakeSynapse) registerSchema(mux *http.ServeMux) {
	f.schema = &fakeSchemaState{
		orgs:     map[string]*fakeOrg{},
		schemas:  map[string][]byte{},
		bindings: map[string]map[string]interface{}{},
		jobs:     map[string]func(w http.ResponseWriter){},
	}
	s := f.schema

	mux.HandleFunc("POST /repo/v1/schema/organization", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			OrganizationName string `json:"organizationName"`
		}
		if !decodeFake(w, r, &req) {
			return
		}
		if err := synapse.ValidateOrganizationName(req.OrganizationName); err != nil {
			writeFakeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if _, ok := s.orgs[req.OrganizationName]; ok {
			writeFakeError(w, http.StatusBadRequest, "organization "+req.OrganizationName+" already exists")
			return
		}
		writeFakeJSON(w, http.StatusCreated, orgJSON(f.createOrg(req.OrganizationName)))
	})

	mux.HandleFunc("GET /repo/v1/schema/organization", func(w http.ResponseWriter, r *http.Request) {
		org, ok := s.orgs[r.URL.Query().Get("name")]
		if !ok {
			writeFakeError(w, http.StatusNotFound, "organization does not exist")
			return
		}
		writeFakeJSON(w, http.StatusOK, orgJSON(org))
	})

	mux.HandleFunc("DELETE /repo/v1/schema/organization/{id}", func(w http.ResponseWriter, r *http.Request) {
		org := f.orgByID(r.PathValue("id"))
		if org == nil {
			writeFakeError(w, http.StatusNotFound, "organization does not exist")
			return
		}
		for uri := range s.schemas {
			if strings.HasPrefix(uri, org.Name+"-") {
				writeFakeError(w, http.StatusBadRequest, "organization "+org.Name+" still has schemas")
				return
			}
		}
		delete(s.orgs, org.Name)
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("GET /repo/v1/schema/organization/{id}/acl", func(w http.ResponseWriter, r *http.Request) {
		org := f.orgByID(r.PathValue("id"))
		if org == nil {
			writeFakeError(w, http.StatusNotFound, "organization does not exist")
			return
		}
		writeFakeJSON(w, http.StatusOK, org.ACL)
	})

	mux.HandleFunc("PUT /repo/v1/schema/organization/{id}/acl", func(w http.ResponseWriter, r *http.Request) {
		org := f.orgByID(r.PathValue("id"))
		if org == nil {
			writeFakeError(w, http.StatusNotFound, "organization does not exist")
			return
		}
		var acl synapse.ACL
		if !decodeFake(w, r, &acl) {
			return
		}
		if acl.Etag != org.ACL.Etag {
			writeFakeError(w, http.StatusPreconditionFailed, "etag mismatch")
			return
		}
		acl.ID, acl.Etag = org.ID, f.newEtag()
		org.ACL = &acl
		writeFakeJSON(w, http.StatusOK, acl)
	})

	mux.HandleFunc("POST /repo/v1/schema/type/create/async/start", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ConcreteType string          `json:"concreteType"`
			Schema       json.RawMessage `json:"schema"`
			DryRun       bool            `json:"dryRun"`
		}
		if !decodeFake(w, r, &req) {
			return
		}
		if req.ConcreteType != "org.sagebionetworks.repo.model.schema.CreateSchemaRequest" {
			writeFakeError(w, http.StatusBadRequest, "wrong concreteType "+req.ConcreteType)
			return
		}
		var head struct {
			ID string `json:"$id"`
		}
		_ = json.Unmarshal(req.Schema, &head)
		prefix := f.srv.URL + "/repo/v1/schema/type/registered/"
		token := strconv.FormatInt(f.newID(), 10)
		fail := func(reason string) {
			s.jobs[token] = func(w http.ResponseWriter) { writeFakeError(w, http.StatusBadRequest, reason) }
			writeFakeJSON(w, http.StatusCreated, map[string]string{"token": token})
		}
		if !strings.HasPrefix(head.ID, prefix) {
			fail("$id must start with " + prefix + ", got " + head.ID)
			return
		}
		uri := strings.TrimPrefix(head.ID, prefix)
		org, _, version, err := synapse.ParseSchemaURI(uri)
		switch {
		case err != nil:
			fail(err.Error())
			return
		case s.orgs[org] == nil:
			fail("organization " + org + " does not exist")
			return
		case version == "":
			fail("the fake only supports versioned schemas")
			return
		case s.schemas[uri] != nil:
			fail("semantic version " + version + " of this schema already exists")
			return
		}
		if !req.DryRun {
			s.schemas[uri] = req.Schema
			s.versions = append(s.versions, uri)
		}
		info := versionInfo(uri)
		s.jobs[token] = func(w http.ResponseWriter) {
			writeFakeJSON(w, http.StatusOK, map[string]interface{}{
				"concreteType":   "org.sagebionetworks.repo.model.schema.CreateSchemaResponse",
				"newVersionInfo": info,
			})
		}
		writeFakeJSON(w, http.StatusCreated, map[string]string{"token": token})
	})

	mux.HandleFunc("GET /repo/v1/schema/type/create/async/get/{token}", func(w http.ResponseWriter, r *http.Request) {
		job, ok := s.jobs[r.PathValue("token")]
		if !ok {
			writeFakeError(w, http.StatusNotFound, "no such job")
			return
		}
		job(w)
	})

	mux.HandleFunc("GET /repo/v1/schema/type/registered/{uri}", func(w http.ResponseWriter, r *http.Request) {
		uri, ok := s.resolve(r.PathValue("uri"))
		if !ok {
			writeFakeError(w, http.StatusNotFound, "schema does not exist")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(s.schemas[uri])
	})

	mux.HandleFunc("DELETE /repo/v1/schema/type/registered/{uri}", func(w http.ResponseWriter, r *http.Request) {
		uri := r.PathValue("uri")
		if _, ok := s.schemas[uri]; ok {
			s.deleteVersion(uri)
			w.WriteHeader(http.StatusOK)
			return
		}
		deleted := false
		for resolved, ok := s.resolve(uri); ok; resolved, ok = s.resolve(uri) {
			s.deleteVersion(resolved)
			deleted = true
		}
		if !deleted {
			writeFakeError(w, http.StatusNotFound, "schema does not exist")
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("PUT /repo/v1/entity/{id}/schema/binding", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, ok := f.entities[id]; !ok {
			writeFakeError(w, http.StatusNotFound, "entity does not exist")
			return
		}
		var req map[string]interface{}
		if !decodeFake(w, r, &req) {
			return
		}
		if fieldString(req, "entityId") != id {
			writeFakeError(w, http.StatusBadRequest, "entityId must match the URL")
			return
		}
		resolved, ok := s.resolve(fieldString(req, "schema$id"))
		if !ok {
			writeFakeError(w, http.StatusNotFound, "schema "+fieldString(req, "schema$id")+" does not exist")
			return
		}
		derived, _ := req["enableDerivedAnnotations"].(bool)
		s.bindings[id] = map[string]interface{}{
			"jsonSchemaVersionInfo":    versionInfo(resolved),
			"objectType":               "entity",
			"enableDerivedAnnotations": derived,
			"createdOn":                fakeTimestamp,
			"createdBy":                fakeUserID,
		}
		writeFakeJSON(w, http.StatusOK, s.bindings[id])
	})

	mux.HandleFunc("GET /repo/v1/entity/{id}/schema/binding", func(w http.ResponseWriter, r *http.Request) {
		b, ok := s.bindings[r.PathValue("id")]
		if !ok {
			writeFakeError(w, http.StatusNotFound, "no schema is bound to the entity")
			return
		}
		writeFakeJSON(w, http.StatusOK, b)
	})

	mux.HandleFunc("DELETE /repo/v1/entity/{id}/schema/binding", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if _, ok := s.bindings[id]; !ok {
			writeFakeError(w, http.StatusNotFound, "no schema is bound to the entity")
			return
		}
		delete(s.bindings, id)
		w.WriteHeader(http.StatusOK)
	})
}
