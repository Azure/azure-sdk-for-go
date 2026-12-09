module github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets/testdata/perf

go 1.26.0

replace github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets => ../..

require (
	github.com/Azure/azure-sdk-for-go/sdk/azcore v1.23.3
	github.com/Azure/azure-sdk-for-go/sdk/azidentity v1.15.0
	github.com/Azure/azure-sdk-for-go/sdk/internal v1.13.0
	github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets v1.5.1
)

require (
	github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/internal v1.2.0 // indirect
	github.com/AzureAD/microsoft-authentication-library-for-go v1.11.0-beta.1.0.20261116231815-3a911b0406f6 // indirect
	github.com/golang-jwt/jwt/v5 v5.3.1 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/kylelemons/godebug v1.1.0 // indirect
	github.com/pkg/browser v0.0.0-20240102092130-5ac0b6a4141c // indirect
	golang.org/x/crypto v0.58.0 // indirect
	golang.org/x/sync v0.24.0 // indirect
	golang.org/x/sys v0.49.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)

// Temporary sibling replacements until the client requires released token-binding modules.
replace github.com/Azure/azure-sdk-for-go/sdk/azcore => ../../../../../azcore

replace github.com/Azure/azure-sdk-for-go/sdk/internal => ../../../../../internal

replace github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/internal => ../../../internal

replace github.com/Azure/azure-sdk-for-go/sdk/azidentity => ../../../../../azidentity
