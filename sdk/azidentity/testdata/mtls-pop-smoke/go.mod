module github.com/Azure/azure-sdk-for-go/sdk/azidentity/testdata/mtls-pop-smoke

go 1.26.0

require (
	github.com/Azure/azure-sdk-for-go/sdk/azcore v1.24.0
	github.com/Azure/azure-sdk-for-go/sdk/azidentity v1.16.0-beta.1
	github.com/Azure/azure-sdk-for-go/sdk/azidentity/attestation v0.1.0-beta.1
	github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets v1.5.0
	github.com/stretchr/testify v1.12.1
)

require (
	github.com/Azure/azure-sdk-for-go/sdk/internal v1.13.1 // indirect
	github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azadmin v1.6.0
	github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azkeys v1.6.0
	github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/internal v1.2.0 // indirect
	github.com/AzureAD/microsoft-authentication-library-for-go v1.11.0-beta.1.0.20261116231815-3a911b0406f6 // indirect
	github.com/golang-jwt/jwt/v5 v5.4.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/kylelemons/godebug v1.1.0 // indirect
	github.com/pkg/browser v0.0.0-20240102092130-5ac0b6a4141c // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/crypto v0.60.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

replace github.com/Azure/azure-sdk-for-go/sdk/azcore => ../../../azcore

replace github.com/Azure/azure-sdk-for-go/sdk/azidentity => ../..

replace github.com/Azure/azure-sdk-for-go/sdk/azidentity/attestation => ../../attestation

replace github.com/Azure/azure-sdk-for-go/sdk/internal => ../../../internal

replace github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azsecrets => ../../../security/keyvault/azsecrets

replace github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/internal => ../../../security/keyvault/internal

replace github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azkeys => ../../../security/keyvault/azkeys

replace github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azadmin => ../../../security/keyvault/azadmin
