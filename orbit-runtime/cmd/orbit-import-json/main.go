// Command orbit-import-json performs an idempotent, one-time import of the
// early local JSON repositories into Orbit's PostgreSQL fact source.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"orbit-runtime/internal/credential"
	"orbit-runtime/internal/enterprise"
	"orbit-runtime/internal/organization"
)

type report struct {
	Enterprise    enterprise.ImportResult `json:"enterprise"`
	Credentials   int                     `json:"credentials"`
	Organizations int                     `json:"organizations"`
}

func main() {
	root := flag.String("data-dir", "./data/enterprise", "legacy enterprise data directory")
	skipCredentials := flag.Bool("skip-credentials", false, "skip legacy credential envelopes (use when their original master key is unavailable)")
	flag.Parse()
	databaseURL := os.Getenv("ORBIT_DATABASE_URL")
	if databaseURL == "" {
		fatal("ORBIT_DATABASE_URL is required")
	}
	ctx := context.Background()
	legacyEnterprise, err := enterprise.NewStore(*root)
	if err != nil {
		fatal(err.Error())
	}
	postgresEnterprise, err := enterprise.NewPostgresRepository(ctx, databaseURL)
	if err != nil {
		fatal(err.Error())
	}
	defer postgresEnterprise.Close()
	result, err := postgresEnterprise.ImportLegacy(ctx, legacyEnterprise)
	if err != nil {
		fatal(err.Error())
	}
	out := report{Enterprise: result}

	if !*skipCredentials {
		key, err := credential.ParseMasterKey(os.Getenv("ORBIT_CREDENTIAL_MASTER_KEY"))
		if err != nil {
			fatal(err.Error())
		}
		postgresCredentials, err := credential.NewPostgresStore(ctx, databaseURL, key)
		if err != nil {
			fatal(err.Error())
		}
		defer postgresCredentials.Close()
		legacyCredentials, err := credential.NewStore(filepath.Join(*root, "credentials"), key)
		if err != nil {
			fatal(err.Error())
		}
		for _, tenant := range mustTenants(legacyEnterprise) {
			items, err := legacyCredentials.List(tenant.ID)
			if err != nil {
				fatal(err.Error())
			}
			for _, item := range items {
				if _, err := postgresCredentials.Resolve(tenant.ID, item.Provider); err == nil {
					continue
				} else if !errors.Is(err, credential.ErrNotFound) {
					fatal(err.Error())
				}
				secret, err := legacyCredentials.Resolve(tenant.ID, item.Provider)
				if err != nil {
					fatal(err.Error())
				}
				if _, err = postgresCredentials.Upsert(tenant.ID, credential.UpsertRequest{Provider: item.Provider, APIKey: secret.APIKey, BaseURL: secret.BaseURL, Model: secret.Model, Label: secret.Label}); err != nil {
					fatal(err.Error())
				}
				out.Credentials++
			}
		}
	}

	legacyOrganization, err := organization.NewStore(*root)
	if err != nil {
		fatal(err.Error())
	}
	postgresOrganization, err := organization.NewPostgresStore(ctx, databaseURL)
	if err != nil {
		fatal(err.Error())
	}
	defer postgresOrganization.Close()
	for _, tenant := range mustTenants(legacyEnterprise) {
		imported, err := postgresOrganization.ImportTenant(legacyOrganization, tenant.ID)
		if err != nil {
			fatal(err.Error())
		}
		if imported {
			out.Organizations++
		}
	}
	encoded, _ := json.MarshalIndent(out, "", "  ")
	fmt.Println(string(encoded))
}

func mustTenants(store *enterprise.Store) []*enterprise.Tenant {
	tenants, err := store.ListTenants()
	if err != nil {
		fatal(err.Error())
	}
	return tenants
}

func fatal(message string) {
	fmt.Fprintln(os.Stderr, "orbit-import-json:", message)
	os.Exit(1)
}
