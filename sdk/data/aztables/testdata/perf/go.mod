module github.com/Azure/azure-sdk-for-go/sdk/data/aztables/testdata/perf

go 1.26.0

require (
	github.com/Azure/azure-sdk-for-go/sdk/azcore v1.24.1
	github.com/Azure/azure-sdk-for-go/sdk/data/aztables v1.4.1
	github.com/Azure/azure-sdk-for-go/sdk/internal v1.13.1
)

require golang.org/x/text v0.44.0 // indirect

replace github.com/Azure/azure-sdk-for-go/sdk/data/aztables => ../..
