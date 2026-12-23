package integrations

import (
	"encoding/json"
	"net/http"
	"strings"
)

// Blueprint describes a pre-configured integration template with synthetic
// fixtures matching public API shapes.
type Blueprint struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Vendor      string `json:"vendor"`
	Description string `json:"description"`
	BasePath    string `json:"base_path"`
}

// Blueprints returns the catalog of built-in mock integration blueprints.
func Blueprints() []Blueprint {
	return []Blueprint{
		{
			ID:          "int_helvetiatel_crm",
			Name:        "HelvetiaTel CRM",
			Vendor:      "HelvetiaTel",
			Description: "Customer profile and open case lookup for HelvetiaTel subscribers.",
			BasePath:    "/v1/customers",
		},
		{
			ID:          "int_salesforce",
			Name:        "Salesforce Query",
			Vendor:      "Salesforce",
			Description: "SOQL query endpoint matching Salesforce REST API v61.0 response shape.",
			BasePath:    "/services/data/v61.0/query",
		},
		{
			ID:          "int_servicenow",
			Name:        "ServiceNow Table API",
			Vendor:      "ServiceNow",
			Description: "Incident lookup matching ServiceNow /api/now/table/incident response shape.",
			BasePath:    "/api/now/table/incident",
		},
		{
			ID:          "int_hubspot",
			Name:        "HubSpot CRM Search",
			Vendor:      "HubSpot",
			Description: "Contact search endpoint matching HubSpot CRM v3 search response shape.",
			BasePath:    "/crm/v3/objects/contacts/search",
		},
		{
			ID:          "int_sap_odata",
			Name:        "SAP OData",
			Vendor:      "SAP",
			Description: "Business Partner lookup matching SAP S/4HANA OData v2 response shape.",
			BasePath:    "/sap/opu/odata/sap/API_BUSINESS_PARTNER/A_BusinessPartner",
		},
	}
}

// RegisterBlueprintRoutes installs synthetic fixture handlers for all five
// blueprints on the given MockResponder.
func RegisterBlueprintRoutes(m *MockResponder) {
	// 1. HelvetiaTel CRM: GET /v1/customers/{id}
	m.HandlePrefix(http.MethodGet, "/v1/customers/", func(req *http.Request, _ []byte) (int, any) {
		id := strings.TrimPrefix(req.URL.Path, "/v1/customers/")
		id = strings.TrimSuffix(id, "/cases")
		if id == "" {
			return http.StatusBadRequest, map[string]any{"error": "customer_id required"}
		}
		if strings.HasSuffix(req.URL.Path, "/cases") {
			return http.StatusOK, map[string]any{
				"customer_id": id,
				"cases":       helvetiaTelCases(id),
			}
		}
		cust := helvetiaTelCustomer(id)
		return http.StatusOK, map[string]any{
			"customer": cust,
			"cases":    helvetiaTelCases(id),
		}
	})

	// 1b. HelvetiaTel CRM: POST /v1/cases
	m.HandleExact(http.MethodPost, "/v1/cases", func(_ *http.Request, body []byte) (int, any) {
		var in map[string]any
		if len(body) > 0 {
			_ = json.Unmarshal(body, &in)
		}
		return http.StatusCreated, map[string]any{
			"id":          "CASE-9042",
			"status":      "open",
			"customer_id": in["customer_id"],
			"subject":     in["subject"],
		}
	})

	// 2. Salesforce Query: GET /services/data/v61.0/query
	m.HandleExact(http.MethodGet, "/services/data/v61.0/query", func(_ *http.Request, _ []byte) (int, any) {
		return http.StatusOK, map[string]any{
			"totalSize": 2,
			"done":      true,
			"records": []any{
				map[string]any{
					"attributes": map[string]any{
						"type": "Account",
						"url":  "/services/data/v61.0/sobjects/Account/0015g00000Helv1",
					},
					"Id":      "0015g00000Helv1",
					"Name":    "Helvetia Fiber AG",
					"Segment": "business",
					"City":    "Zurich",
				},
				map[string]any{
					"attributes": map[string]any{
						"type": "Account",
						"url":  "/services/data/v61.0/sobjects/Account/0015g00000Helv2",
					},
					"Id":      "0015g00000Helv2",
					"Name":    "AlpenCloud GmbH",
					"Segment": "enterprise",
					"City":    "Basel",
				},
			},
		}
	})

	// 3. ServiceNow Table API: GET /api/now/table/incident
	m.HandleExact(http.MethodGet, "/api/now/table/incident", func(_ *http.Request, _ []byte) (int, any) {
		return http.StatusOK, map[string]any{
			"result": []any{
				map[string]any{
					"sys_id":            "a8f4c12047121100",
					"number":            "INC0010421",
					"short_description": "Fiber ONT packet loss in Zurich District 4",
					"state":             "2",
					"priority":          "1",
					"assignment_group":  "Fiber NOC DE",
				},
				map[string]any{
					"sys_id":            "b9e5d23158232211",
					"number":            "INC0010422",
					"short_description": "Mobile billing PDF delayed",
					"state":             "1",
					"priority":          "3",
					"assignment_group":  "Billing Ops",
				},
			},
		}
	})

	// 4. HubSpot CRM Search: POST /crm/v3/objects/contacts/search
	m.HandleExact(http.MethodPost, "/crm/v3/objects/contacts/search", func(_ *http.Request, _ []byte) (int, any) {
		return http.StatusOK, map[string]any{
			"total": 1,
			"results": []any{
				map[string]any{
					"id": "849201",
					"properties": map[string]any{
						"email":          "mara.keller@example.ch",
						"firstname":      "Mara",
						"lastname":       "Keller",
						"lifecyclestage": "customer",
					},
					"createdAt": "2025-03-14T10:15:00.000Z",
					"updatedAt": "2026-12-20T08:40:00.000Z",
				},
			},
		}
	})

	// 5. SAP OData: GET /sap/opu/odata/sap/API_BUSINESS_PARTNER/A_BusinessPartner
	m.HandleExact(http.MethodGet, "/sap/opu/odata/sap/API_BUSINESS_PARTNER/A_BusinessPartner", func(_ *http.Request, _ []byte) (int, any) {
		return http.StatusOK, map[string]any{
			"d": map[string]any{
				"results": []any{
					map[string]any{
						"__metadata": map[string]any{
							"id":   "https://mock.hotline.internal/sap/opu/odata/sap/API_BUSINESS_PARTNER/A_BusinessPartner('100042')",
							"type": "API_BUSINESS_PARTNER.A_BusinessPartnerType",
						},
						"BusinessPartner":         "100042",
						"BusinessPartnerFullName": "SwissGrid Telecom AG",
						"BusinessPartnerCategory": "2",
						"Language":                "DE",
					},
				},
			},
		}
	})
}

func helvetiaTelCustomer(id string) map[string]any {
	switch id {
	case "C-0012":
		return map[string]any{
			"id":      "C-0012",
			"name":    "Lukas Berger",
			"segment": "business",
			"plan":    "fiber-10g",
			"city":    "Zurich",
		}
	case "C-0044":
		return map[string]any{
			"id":      "C-0044",
			"name":    "Elena Frei",
			"segment": "residential",
			"plan":    "mobile-unlimited",
			"city":    "Bern",
		}
	default:
		return map[string]any{
			"id":      id,
			"name":    "Demo Subscriber",
			"segment": "residential",
			"plan":    "fiber-1g",
			"city":    "Basel",
		}
	}
}

func helvetiaTelCases(customerID string) []any {
	if customerID == "C-0012" {
		return []any{
			map[string]any{"id": "CASE-701", "status": "open", "topic": "fiber_outage"},
			map[string]any{"id": "CASE-702", "status": "pending", "topic": "router_swap"},
		}
	}
	return []any{}
}

// DefaultDataActions returns ready-to-use DataAction definitions wired to the
// five mock blueprints.
func DefaultDataActions() []DataAction {
	return []DataAction{
		{
			ID:            "da_crm_customer_lookup",
			IntegrationID: "int_helvetiatel_crm",
			Version:       3,
			State:         "published",
			Method:        http.MethodGet,
			URLTemplate:   "{{base_url}}/v1/customers/{{input.customer_id}}",
			Headers:       map[string]string{"Accept": "application/json"},
			InputSchema: &InputSchema{
				Type:     "object",
				Required: []string{"customer_id"},
				Properties: map[string]PropertySchema{
					"customer_id": {Type: "string", Pattern: `^C-[0-9]{4}$`},
				},
			},
			OutputMap: map[string]string{
				"name":       "$.customer.name",
				"segment":    "$.customer.segment",
				"open_cases": "$.cases.length()",
			},
			TimeoutMs: 3000,
			Retry:     RetryPolicy{Max: 2, BackoffMs: 10},
		},
		{
			ID:            "da_salesforce_account_query",
			IntegrationID: "int_salesforce",
			Version:       1,
			State:         "published",
			Method:        http.MethodGet,
			URLTemplate:   "{{base_url}}/services/data/v61.0/query?q={{input.soql}}",
			Headers:       map[string]string{"Accept": "application/json"},
			OutputMap: map[string]string{
				"total":      "$.totalSize",
				"first_name": "$.records[0].Name",
				"names":      "$.records[*].Name",
			},
			TimeoutMs: 3000,
			Retry:     RetryPolicy{Max: 2, BackoffMs: 10},
		},
		{
			ID:            "da_servicenow_incidents",
			IntegrationID: "int_servicenow",
			Version:       1,
			State:         "published",
			Method:        http.MethodGet,
			URLTemplate:   "{{base_url}}/api/now/table/incident",
			Headers:       map[string]string{"Accept": "application/json"},
			OutputMap: map[string]string{
				"count":        "$.result.length()",
				"first_number": "$.result[0].number",
				"numbers":      "$.result[*].number",
			},
			TimeoutMs: 3000,
			Retry:     RetryPolicy{Max: 2, BackoffMs: 10},
		},
		{
			ID:            "da_hubspot_contact_search",
			IntegrationID: "int_hubspot",
			Version:       1,
			State:         "published",
			Method:        http.MethodPost,
			URLTemplate:   "{{base_url}}/crm/v3/objects/contacts/search",
			Headers:       map[string]string{"Accept": "application/json", "Content-Type": "application/json"},
			BodyTemplate:  `{"query":"{{input.email}}"}`,
			OutputMap: map[string]string{
				"total":      "$.total",
				"contact_id": "$.results[0].id",
				"email":      "$.results[0].properties.email",
			},
			TimeoutMs: 3000,
			Retry:     RetryPolicy{Max: 2, BackoffMs: 10},
		},
		{
			ID:            "da_sap_business_partner",
			IntegrationID: "int_sap_odata",
			Version:       1,
			State:         "published",
			Method:        http.MethodGet,
			URLTemplate:   "{{base_url}}/sap/opu/odata/sap/API_BUSINESS_PARTNER/A_BusinessPartner",
			Headers:       map[string]string{"Accept": "application/json"},
			OutputMap: map[string]string{
				"partner_id": "$.d.results[0].BusinessPartner",
				"full_name":  "$.d.results[0].BusinessPartnerFullName",
				"count":      "$.d.results.length()",
			},
			TimeoutMs: 3000,
			Retry:     RetryPolicy{Max: 2, BackoffMs: 10},
		},
	}
}
