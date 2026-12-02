module github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/internal

go 1.26.0

require (
	github.com/Azure/azure-sdk-for-go/sdk/azcore v1.23.3
	github.com/Azure/azure-sdk-for-go/sdk/internal v1.13.0
	github.com/stretchr/testify v1.12.1
)

require go.yaml.in/yaml/v3 v3.0.6 // indirect

replace github.com/Azure/azure-sdk-for-go/sdk/azcore => ../../../azcore

replace github.com/Azure/azure-sdk-for-go/sdk/internal => ../../../internal
