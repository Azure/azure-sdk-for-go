// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package azbatch_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/fake"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/batch/azbatch"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/mock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var ctx = context.Background()

func TestNewClient(t *testing.T) {
	t.Parallel()
	for _, options := range []*azbatch.ClientOptions{nil, {}} {
		client, err := azbatch.NewClient("https://batch.local", &fake.TokenCredential{}, options)
		require.NoError(t, err)
		require.NotNil(t, client)
	}
}

func TestCreateJobRequest(t *testing.T) {
	t.Parallel()
	srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
	defer close()
	date := time.Date(2026, time.November, 18, 0, 0, 0, 0, time.UTC)
	srv.AppendResponse(
		mock.WithStatusCode(http.StatusCreated),
		mock.WithHeader("ETag", `"etag"`),
		mock.WithHeader("request-id", "server-request-id"),
		mock.WithPredicate(func(req *http.Request) bool {
			assert.Equal(t, http.MethodPost, req.Method)
			assert.Equal(t, "/jobs", req.URL.Path)
			assert.Equal(t, "2026-10-01", req.URL.Query().Get("api-version"))
			assert.Equal(t, "42", req.URL.Query().Get("timeOut"))
			assert.Equal(t, "request-id", req.Header.Get("client-request-id"))
			assert.Equal(t, date.Format(http.TimeFormat), req.Header.Get("ocp-date"))
			body, err := io.ReadAll(req.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, `{"id":"job","poolInfo":{"poolId":"pool"}}`, string(body))
			return true
		}),
	)
	// A matching predicate also consumes the following queued response.
	srv.AppendResponse()
	client, err := azbatch.NewClient("https://batch.local", &fake.TokenCredential{}, &azbatch.ClientOptions{
		ClientOptions: azcore.ClientOptions{Transport: srv},
	})
	require.NoError(t, err)
	response, err := client.CreateJob(ctx, azbatch.CreateJobContent{
		ID:       to.Ptr("job"),
		PoolInfo: &azbatch.PoolInfo{PoolID: to.Ptr("pool")},
	}, &azbatch.CreateJobOptions{
		ClientRequestID: to.Ptr("request-id"),
		OCPDate:         &date,
		Timeout:         to.Ptr(int32(42)),
	})
	require.NoError(t, err)
	require.Equal(t, to.Ptr(azcore.ETag(`"etag"`)), response.ETag)
	require.Equal(t, to.Ptr("server-request-id"), response.RequestID)
}

func TestOptionalRequestBodies(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name       string
		path       string
		statusCode int
		body       string
		call       func(*azbatch.Client, bool) error
	}{
		{
			name:       "DeallocateNode",
			path:       "/pools/pool/nodes/node/deallocate",
			statusCode: http.StatusAccepted,
			body:       `{"nodeDeallocateOption":"taskcompletion"}`,
			call: func(client *azbatch.Client, withBody bool) error {
				options := &azbatch.DeallocateNodeOptions{}
				if withBody {
					options.Options = &azbatch.DeallocateNodeContent{
						NodeDeallocateOption: to.Ptr(azbatch.NodeDeallocateOptionTaskCompletion),
					}
				}
				_, err := client.DeallocateNode(ctx, "pool", "node", options)
				return err
			},
		},
		{
			name:       "DisableNodeScheduling",
			path:       "/pools/pool/nodes/node/disablescheduling",
			statusCode: http.StatusOK,
			body:       `{"nodeDisableSchedulingOption":"taskcompletion"}`,
			call: func(client *azbatch.Client, withBody bool) error {
				options := &azbatch.DisableNodeSchedulingOptions{}
				if withBody {
					options.Options = &azbatch.DisableNodeSchedulingContent{
						NodeDisableSchedulingOption: to.Ptr(azbatch.NodeDisableSchedulingOptionTaskCompletion),
					}
				}
				_, err := client.DisableNodeScheduling(ctx, "pool", "node", options)
				return err
			},
		},
		{
			name:       "RebootNode",
			path:       "/pools/pool/nodes/node/reboot",
			statusCode: http.StatusAccepted,
			body:       `{"nodeRebootOption":"taskcompletion"}`,
			call: func(client *azbatch.Client, withBody bool) error {
				options := &azbatch.RebootNodeOptions{}
				if withBody {
					options.Options = &azbatch.RebootNodeContent{
						NodeRebootKind: to.Ptr(azbatch.NodeRebootKindTaskCompletion),
					}
				}
				_, err := client.RebootNode(ctx, "pool", "node", options)
				return err
			},
		},
		{
			name:       "ReimageNode",
			path:       "/pools/pool/nodes/node/reimage",
			statusCode: http.StatusAccepted,
			body:       `{"nodeReimageOption":"taskcompletion"}`,
			call: func(client *azbatch.Client, withBody bool) error {
				options := &azbatch.ReimageNodeOptions{}
				if withBody {
					options.Options = &azbatch.ReimageNodeContent{
						NodeReimageOption: to.Ptr(azbatch.NodeReimageOptionTaskCompletion),
					}
				}
				_, err := client.ReimageNode(ctx, "pool", "node", options)
				return err
			},
		},
		{
			name:       "TerminateJob",
			path:       "/jobs/job/terminate",
			statusCode: http.StatusAccepted,
			body:       `{"terminateReason":"requested by user"}`,
			call: func(client *azbatch.Client, withBody bool) error {
				options := &azbatch.TerminateJobOptions{}
				if withBody {
					options.Options = &azbatch.TerminateJobContent{
						TerminationReason: to.Ptr("requested by user"),
					}
				}
				_, err := client.TerminateJob(ctx, "job", options)
				return err
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, body := range []struct {
				name    string
				include bool
			}{
				{name: "WithBody", include: true},
				{name: "WithoutBody"},
			} {
				t.Run(body.name, func(t *testing.T) {
					t.Parallel()
					srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
					defer close()
					srv.AppendResponse(
						mock.WithStatusCode(test.statusCode),
						mock.WithPredicate(func(req *http.Request) bool {
							assert.Equal(t, http.MethodPost, req.Method)
							assert.Equal(t, test.path, req.URL.Path)
							assert.Equal(t, "2026-10-01", req.URL.Query().Get("api-version"))
							data, err := io.ReadAll(req.Body)
							assert.NoError(t, err)
							if body.include {
								assert.Equal(t, "application/json; odata=minimalmetadata", req.Header.Get("Content-Type"))
								assert.JSONEq(t, test.body, string(data))
							} else {
								assert.Empty(t, data)
								assert.Empty(t, req.Header.Get("Content-Type"))
							}
							return true
						}),
					)
					srv.AppendResponse()
					client, err := azbatch.NewClient("https://batch.local", &fake.TokenCredential{}, &azbatch.ClientOptions{
						ClientOptions: azcore.ClientOptions{Transport: srv},
					})
					require.NoError(t, err)
					require.NoError(t, test.call(client, body.include))
				})
			}
		})
	}
}

func TestFileResponseHeaders(t *testing.T) {
	t.Parallel()
	created := time.Date(2026, time.November, 18, 0, 0, 0, 0, time.UTC)
	check := func(t *testing.T, requestID *string, directory *bool, mode, url *string, creationTime *time.Time) {
		t.Helper()
		assert.Equal(t, to.Ptr("server-request-id"), requestID)
		assert.Equal(t, to.Ptr(false), directory)
		assert.Equal(t, to.Ptr("0644"), mode)
		assert.Equal(t, to.Ptr("https://batch.local/file.txt"), url)
		require.NotNil(t, creationTime)
		assert.WithinDuration(t, created, *creationTime, 0)
	}
	for _, test := range []struct {
		name string
		get  func(*testing.T, *azbatch.Client)
	}{
		{
			name: "NodeFile",
			get: func(t *testing.T, client *azbatch.Client) {
				response, err := client.GetNodeFile(ctx, "pool", "node", "file.txt", nil)
				require.NoError(t, err)
				defer func() { assert.NoError(t, response.Body.Close()) }()
				check(t, response.RequestID, response.OCPBatchFileIsDirectory, response.OCPBatchFileMode, response.OCPBatchFileURL, response.OCPCreationTime)
			},
		},
		{
			name: "NodeFileProperties",
			get: func(t *testing.T, client *azbatch.Client) {
				response, err := client.GetNodeFileProperties(ctx, "pool", "node", "file.txt", nil)
				require.NoError(t, err)
				check(t, response.RequestID, response.OCPBatchFileIsDirectory, response.OCPBatchFileMode, response.OCPBatchFileURL, response.OCPCreationTime)
			},
		},
		{
			name: "TaskFile",
			get: func(t *testing.T, client *azbatch.Client) {
				response, err := client.GetTaskFile(ctx, "job", "task", "file.txt", nil)
				require.NoError(t, err)
				defer func() { assert.NoError(t, response.Body.Close()) }()
				check(t, response.RequestID, response.OCPBatchFileIsDirectory, response.OCPBatchFileMode, response.OCPBatchFileURL, response.OCPCreationTime)
			},
		},
		{
			name: "TaskFileProperties",
			get: func(t *testing.T, client *azbatch.Client) {
				response, err := client.GetTaskFileProperties(ctx, "job", "task", "file.txt", nil)
				require.NoError(t, err)
				check(t, response.RequestID, response.OCPBatchFileIsDirectory, response.OCPBatchFileMode, response.OCPBatchFileURL, response.OCPCreationTime)
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			srv, close := mock.NewServer(mock.WithTransformAllRequestsToTestServerUrl())
			defer close()
			srv.SetResponse(
				mock.WithHeader("request-id", "server-request-id"),
				mock.WithHeader("ocp-batch-file-isdirectory", "false"),
				mock.WithHeader("ocp-batch-file-mode", "0644"),
				mock.WithHeader("ocp-batch-file-url", "https://batch.local/file.txt"),
				mock.WithHeader("ocp-creation-time", created.Format(http.TimeFormat)),
			)
			client, err := azbatch.NewClient("https://batch.local", &fake.TokenCredential{}, &azbatch.ClientOptions{
				ClientOptions: azcore.ClientOptions{Transport: srv},
			})
			require.NoError(t, err)
			test.get(t, client)
		})
	}
}

func TestApplications(t *testing.T) {
	client := record(t)
	for apps := client.NewListApplicationsPager(nil); apps.More(); {
		page, err := apps.NextPage(ctx)
		require.NoError(t, err)
		require.NotNil(t, page)
		for _, app := range page.Value {
			require.NotNil(t, app)
			require.NotNil(t, app.ID)
			ga, err := client.GetApplication(ctx, *app.ID, nil)
			require.NoError(t, err)
			require.NotNil(t, ga)
		}
	}
}

func TestDeallocateNode(t *testing.T) {
	client, poolID := createDefaultPool(t)
	node := firstReadyNode(t, client, poolID)
	dn, err := client.DeallocateNode(ctx, poolID, *node.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, dn)

	_, err = poll(
		func() azbatch.Node {
			gn, err := client.GetNode(ctx, poolID, *node.ID, nil)
			require.NoError(t, err)
			return gn.Node
		},
		func(n azbatch.Node) bool {
			return n.State != nil && *n.State == azbatch.NodeStateDeallocated
		},
		7*time.Minute,
	)
	require.NoError(t, err)

	sn, err := client.StartNode(ctx, poolID, *node.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, sn)
}

func TestJob(t *testing.T) {
	client, poolID := createDefaultPool(t)

	t.Run("Schedule", func(t *testing.T) {
		client := record(t)
		id := randomString(t)
		schedule := azbatch.CreateJobScheduleContent{
			DisplayName: to.Ptr(id),
			ID:          to.Ptr(id),
			JobSpecification: &azbatch.JobSpecification{
				PoolInfo: &azbatch.PoolInfo{PoolID: to.Ptr(poolID)},
			},
			Metadata: []azbatch.MetadataItem{
				{
					Name:  to.Ptr("key"),
					Value: to.Ptr("value"),
				},
			},
			Schedule: &azbatch.JobScheduleConfiguration{
				RecurrenceInterval: to.Ptr("PT1H"),
			},
		}
		cj, err := client.CreateJobSchedule(ctx, schedule, nil)
		require.NoError(t, err)
		require.NotNil(t, cj)

		rj, err := client.ReplaceJobSchedule(ctx, id, azbatch.JobSchedule{
			ID: to.Ptr(id + "2"),
			JobSpecification: &azbatch.JobSpecification{
				PoolInfo: &azbatch.PoolInfo{PoolID: to.Ptr(poolID)},
			},
			Schedule: &azbatch.JobScheduleConfiguration{
				RecurrenceInterval: to.Ptr("PT2H"),
			},
		}, nil)
		require.NoError(t, err)
		require.NotNil(t, rj)

		gj, err := client.GetJobSchedule(ctx, *schedule.ID, nil)
		require.NoError(t, err)
		require.NotNil(t, gj)

		uj, err := client.UpdateJobSchedule(ctx, *schedule.ID, azbatch.UpdateJobScheduleContent{
			Metadata: []azbatch.MetadataItem{
				{
					Name:  to.Ptr("key"),
					Value: to.Ptr("value"),
				},
			},
		}, nil)
		require.NoError(t, err)
		require.NotNil(t, uj)

		ex, err := client.JobScheduleExists(ctx, *schedule.ID, nil)
		require.NoError(t, err)
		require.NotNil(t, ex)

		for scheds := client.NewListJobSchedulesPager(nil); scheds.More(); {
			_, err := scheds.NextPage(ctx)
			require.NoError(t, err)
		}

		for jobs := client.NewListJobsFromSchedulePager(*schedule.ID, nil); jobs.More(); {
			_, err := jobs.NextPage(ctx)
			require.NoError(t, err)
		}

		disj, err := client.DisableJobSchedule(ctx, id, nil)
		require.NoError(t, err)
		require.NotNil(t, disj)

		ej, err := client.EnableJobSchedule(ctx, id, nil)
		require.NoError(t, err)
		require.NotNil(t, ej)

		tj, err := client.TerminateJobSchedule(ctx, id, nil)
		require.NoError(t, err)
		require.NotNil(t, tj)

		dj, err := client.DeleteJobSchedule(ctx, id, nil)
		require.NoError(t, err)
		require.NotNil(t, dj)
	})

	jid := randomString(t)
	cj, err := client.CreateJob(ctx, azbatch.CreateJobContent{
		Constraints: &azbatch.JobConstraints{
			MaxWallClockTime: to.Ptr("PT1H"),
		},
		ID:                   to.Ptr(jid),
		JobPreparationTask:   &azbatch.JobPreparationTask{CommandLine: to.Ptr("/bin/sh -c 'echo preparing'")},
		JobReleaseTask:       &azbatch.JobReleaseTask{CommandLine: to.Ptr("/bin/sh -c 'echo release'")},
		AllTasksCompleteMode: to.Ptr(azbatch.AllTasksCompleteModeNoAction),
		PoolInfo:             &azbatch.PoolInfo{PoolID: to.Ptr(poolID)},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, cj)
	t.Cleanup(func() {
		dj, err := client.DeleteJob(ctx, jid, nil)
		require.NoError(t, err)
		require.NotNil(t, dj)
	})

	disj, err := client.DisableJob(ctx, jid, azbatch.DisableJobContent{
		DisableTasks: to.Ptr(azbatch.DisableJobOptionWait),
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, disj)

	ej, err := client.EnableJob(ctx, jid, nil)
	require.NoError(t, err)
	require.NotNil(t, ej)

	gj, err := client.GetJob(ctx, jid, nil)
	require.NoError(t, err)
	require.NotNil(t, gj)

	uj, err := client.UpdateJob(ctx, jid, azbatch.UpdateJobContent{
		Constraints: &azbatch.JobConstraints{
			MaxWallClockTime: to.Ptr("PT2H"),
		},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, uj)

	for jobs := client.NewListJobsPager(nil); jobs.More(); {
		_, err := jobs.NextPage(ctx)
		require.NoError(t, err)
	}

	rj, err := client.ReplaceJob(ctx, jid, azbatch.Job{
		ID:       to.Ptr(jid + "2"),
		PoolInfo: &azbatch.PoolInfo{PoolID: to.Ptr(poolID)},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, rj)

	for status := client.NewListJobPreparationAndReleaseTaskStatusPager(jid, nil); status.More(); {
		_, err := status.NextPage(ctx)
		require.NoError(t, err)
	}

	tj, err := client.TerminateJob(ctx, jid, nil)
	require.NoError(t, err)
	require.NotNil(t, tj)

}

func TestListSupportedImages(t *testing.T) {
	client := record(t)
	for images := client.NewListSupportedImagesPager(nil); images.More(); {
		page, err := images.NextPage(ctx)
		require.NoError(t, err)
		require.NotNil(t, page)
	}
}

func TestNode(t *testing.T) {
	client := record(t)
	pool := defaultPoolContent(t)
	pool.NetworkConfiguration = &azbatch.NetworkConfiguration{
		EndpointConfiguration: &azbatch.PoolEndpointConfiguration{
			InboundNATPools: []azbatch.InboundNATPool{
				{
					BackendPort:            to.Ptr(int32(22)),
					FrontendPortRangeStart: to.Ptr(int32(1)),
					FrontendPortRangeEnd:   to.Ptr(int32(42)),
					Name:                   to.Ptr("ssh"),
					NetworkSecurityGroupRules: []azbatch.NetworkSecurityGroupRule{
						{
							Access:              to.Ptr(azbatch.NetworkSecurityGroupRuleAccessDeny),
							Priority:            to.Ptr(int32(150)),
							SourceAddressPrefix: to.Ptr("Internet"),
						},
					},
					Protocol: to.Ptr(azbatch.InboundEndpointProtocolTCP),
				},
			},
		},
	}
	pool.StartTask = &azbatch.StartTask{
		CommandLine: to.Ptr("/bin/sh -c 'echo done > $AZ_BATCH_NODE_SHARED_DIR/test.txt'"),
	}
	poolID := *pool.ID
	_, err := client.CreatePool(ctx, pool, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = client.DeletePool(ctx, poolID, nil) })

	node := firstReadyNode(t, client, poolID)

	ga, err := client.GetNode(ctx, poolID, *node.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, ga)

	for counts := client.NewListPoolNodeCountsPager(nil); counts.More(); {
		page, err := counts.NextPage(ctx)
		require.NoError(t, err)
		require.NotNil(t, page)
	}

	rl, err := client.GetNodeRemoteLoginSettings(ctx, poolID, *node.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, rl)

	// TODO: InstanceViewStatus.Level is defined as a string enum but Batch returns a number
	// for exts := client.NewListNodeExtensionsPager(poolID, *node.ID, nil); exts.More(); {
	// 	page, err := exts.NextPage(ctx)
	// 	require.NotNil(t, page)
	// 	require.NoError(t, err)
	// 	for _, ext := range page.Value {
	// 		require.NotNil(t, ext)
	// 		require.NotNil(t, ext.VMExtension)
	// 		require.NotNil(t, ext.VMExtension.Name)
	// 		ge, err := client.GetNodeExtension(ctx, poolID, *node.ID, *ext.VMExtension.Name, nil)
	// 		require.NoError(t, err)
	// 		require.NotNil(t, ge)
	// 	}
	// }

	sn, err := client.DisableNodeScheduling(ctx, poolID, *node.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, sn)

	en, err := client.EnableNodeScheduling(ctx, poolID, *node.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, en)

	ul, err := client.UploadNodeLogs(ctx, poolID, *node.ID, azbatch.UploadNodeLogsContent{
		ContainerURL: to.Ptr("http://localhost"),
		StartTime:    to.Ptr(time.Now().Add(-time.Minute)),
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, ul)

	cu, err := client.CreateNodeUser(ctx, poolID, *node.ID, azbatch.CreateNodeUserContent{
		Name:     to.Ptr("username"),
		Password: to.Ptr("password"),
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, cu)

	ru, err := client.ReplaceNodeUser(ctx, poolID, *node.ID, "username", azbatch.UpdateNodeUserContent{
		Password: to.Ptr("password2"),
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, ru)

	du, err := client.DeleteNodeUser(ctx, poolID, *node.ID, "username", nil)
	require.NoError(t, err)
	require.NotNil(t, du)

	var file azbatch.NodeFile
	files := client.NewListNodeFilesPager(poolID, *node.ID, &azbatch.ListNodeFilesOptions{Recursive: to.Ptr(true)})
	for files.More() {
		p, err := files.NextPage(ctx)
		require.NoError(t, err)
		for _, f := range p.Value {
			if f.Name != nil && strings.HasSuffix(*f.Name, "test.txt") {
				file = f
				break
			}
		}
	}
	require.NotNil(t, file, "didn't find test file")

	gf, err := client.GetNodeFile(ctx, poolID, *node.ID, *file.Name, nil)
	require.NoError(t, err)
	require.NotNil(t, gf)

	fp, err := client.GetNodeFileProperties(ctx, poolID, *node.ID, *file.Name, nil)
	require.NoError(t, err)
	require.NotNil(t, fp)

	df, err := client.DeleteNodeFile(ctx, poolID, *node.ID, *file.Name, nil)
	require.NoError(t, err)
	require.NotNil(t, df)

	rm, err := client.RemoveNodes(ctx, poolID, azbatch.RemoveNodeContent{
		NodeIDs: []string{*node.ID},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, rm)
}

func TestPool(t *testing.T) {
	client := record(t)
	pool := defaultPoolContent(t)
	pool.TargetDedicatedNodes = to.Ptr(int32(0))
	cp, err := client.CreatePool(ctx, pool, nil)
	require.NoError(t, err)
	require.NotNil(t, cp)
	t.Cleanup(func() {
		dr, err := client.DeletePool(ctx, *pool.ID, nil)
		require.NoError(t, err)
		require.NotNil(t, dr)
	})

	pe, err := client.PoolExists(ctx, *pool.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, pe)

	for nc := client.NewListPoolNodeCountsPager(nil); nc.More(); {
		_, err := nc.NextPage(ctx)
		require.NoError(t, err)
	}

	for pools := client.NewListPoolsPager(nil); pools.More(); {
		_, err := pools.NextPage(ctx)
		require.NoError(t, err)
	}

	up, err := client.UpdatePool(ctx, *pool.ID, azbatch.UpdatePoolContent{
		Metadata: []azbatch.MetadataItem{
			{
				Name:  to.Ptr("key"),
				Value: to.Ptr("value"),
			},
		},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, up)

	// TODO: always fails with 500
	// rpp, err := client.ReplacePoolProperties(ctx, *pool.ID, azbatch.ReplacePoolContent{
	// 	ApplicationPackageReferences: azcore.NullValue[[]azbatch.ApplicationPackageReference](),
	// 	CertificateReferences:        azcore.NullValue[[]azbatch.CertificateReference](),
	// 	Metadata:                     azcore.NullValue[[]azbatch.MetadataItem](),
	// }, nil)
	// require.NoError(t, err)
	// require.NotNil(t, rpp)

	_, err = poll(
		func() azbatch.Pool {
			gp, err := client.GetPool(ctx, *pool.ID, &azbatch.GetPoolOptions{Select: []string{"allocationState"}})
			require.NoError(t, err)
			return gp.Pool
		},
		func(p azbatch.Pool) bool {
			return p.AllocationState != nil && *p.AllocationState == azbatch.AllocationStateSteady
		},
		5*time.Minute,
	)
	require.NoError(t, err)

	ar, err := client.EnablePoolAutoScale(ctx, *pool.ID, azbatch.EnablePoolAutoScaleContent{
		AutoScaleEvaluationInterval: to.Ptr("PT1H"),
		AutoScaleFormula:            to.Ptr("$TargetDedicatedNodes=0"),
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, ar)

	eva, err := client.EvaluatePoolAutoScale(ctx, *pool.ID, azbatch.EvaluatePoolAutoScaleContent{
		AutoScaleFormula: to.Ptr("$TargetDedicatedNodes=0"),
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, eva)

	dr, err := client.DisablePoolAutoScale(ctx, *pool.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, dr)

	steady(t, client, *pool.ID)
	require.NoError(t, err)
	rp, err := client.ResizePool(ctx, *pool.ID, azbatch.ResizePoolContent{
		NodeDeallocationOption: to.Ptr(azbatch.NodeDeallocationOptionRequeue),
		TargetDedicatedNodes:   to.Ptr(*pool.TargetDedicatedNodes + 1),
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, rp)

	sr, err := client.StopPoolResize(ctx, *pool.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, sr)
}

func TestRebootNode(t *testing.T) {
	client, poolID := createDefaultPool(t)
	node := firstReadyNode(t, client, poolID)
	rn, err := client.RebootNode(ctx, poolID, *node.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, rn)
}

func TestReimageNode(t *testing.T) {
	client, poolID := createDefaultPool(t)
	node := firstReadyNode(t, client, poolID)
	rn, err := client.ReimageNode(ctx, poolID, *node.ID, nil)
	require.NoError(t, err)
	require.NotNil(t, rn)
}

func TestModelAcronyms(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		model any
		body  string
	}{
		{
			model: &azbatch.OSDisk{DiskSizeGB: to.Ptr(int32(64))},
			body:  `{"diskSizeGB":64}`,
		},
		{
			model: &azbatch.JobNetworkConfiguration{SkipWithdrawFromVNet: to.Ptr(true)},
			body:  `{"skipWithdrawFromVNet":true}`,
		},
		{
			model: &azbatch.NetworkConfiguration{
				DynamicVNetAssignmentScope: to.Ptr(azbatch.DynamicVNetAssignmentScopeJob),
			},
			body: `{"dynamicVNetAssignmentScope":"job"}`,
		},
		{
			model: &azbatch.JobStatistics{
				ReadIOGiB:  to.Ptr(float32(1.5)),
				WriteIOGiB: to.Ptr(float32(2.5)),
				ReadIOPS:   to.Ptr(int64(3)),
				WriteIOPS:  to.Ptr(int64(4)),
			},
			body: `{"readIOGiB":1.5,"writeIOGiB":2.5,"readIOps":"3","writeIOps":"4"}`,
		},
		{
			model: &azbatch.JobScheduleStatistics{
				ReadIOGiB:  to.Ptr(float32(1.5)),
				WriteIOGiB: to.Ptr(float32(2.5)),
			},
			body: `{"readIOGiB":1.5,"writeIOGiB":2.5}`,
		},
		{
			model: &azbatch.TaskStatistics{
				ReadIOGiB:  to.Ptr(float32(1.5)),
				WriteIOGiB: to.Ptr(float32(2.5)),
			},
			body: `{"readIOGiB":1.5,"writeIOGiB":2.5}`,
		},
		{
			model: &azbatch.VirtualMachineConfiguration{
				OSDisk: &azbatch.OSDisk{DiskSizeGB: to.Ptr(int32(64))},
			},
			body: `{"osDisk":{"diskSizeGB":64}}`,
		},
	} {
		t.Run(reflect.TypeOf(test.model).Elem().Name(), func(t *testing.T) {
			t.Parallel()
			data, err := json.Marshal(test.model)
			require.NoError(t, err)
			assert.JSONEq(t, test.body, string(data))
			decoded := reflect.New(reflect.TypeOf(test.model).Elem()).Interface()
			require.NoError(t, json.Unmarshal([]byte(test.body), decoded))
			assert.Equal(t, test.model, decoded)
		})
	}
}

func TestSerDe(t *testing.T) {
	t.Parallel()
	for _, model := range []interface {
		json.Marshaler
		json.Unmarshaler
	}{
		&azbatch.AccountListSupportedImagesResult{},
		&azbatch.CreateTaskCollectionResult{},
		&azbatch.AffinityInfo{},
		&azbatch.Application{},
		&azbatch.ApplicationListResult{},
		&azbatch.ApplicationPackageReference{},
		&azbatch.AutoPoolSpecification{},
		&azbatch.AutoScaleRun{},
		&azbatch.AutoScaleRunError{},
		&azbatch.AutoUserSpecification{},
		&azbatch.AutomaticOSUpgradePolicy{},
		&azbatch.AzureBlobFileSystemConfiguration{},
		&azbatch.AzureFileShareConfiguration{},
		&azbatch.CIFSMountConfiguration{},
		&azbatch.ContainerConfiguration{},
		&azbatch.ContainerHostBindMountEntry{},
		&azbatch.ContainerRegistryReference{},
		&azbatch.CreateJobContent{},
		&azbatch.CreateJobScheduleContent{},
		&azbatch.CreateNodeUserContent{},
		&azbatch.CreatePoolContent{},
		&azbatch.CreateTaskContent{},
		&azbatch.DataDisk{},
		&azbatch.DeallocateNodeContent{},
		&azbatch.DiffDiskSettings{},
		&azbatch.DisableJobContent{},
		&azbatch.DisableNodeSchedulingContent{},
		&azbatch.DiskEncryptionConfiguration{},
		&azbatch.EnablePoolAutoScaleContent{},
		&azbatch.EnvironmentSetting{},
		&azbatch.Error{},
		&azbatch.ErrorDetail{},
		&azbatch.ErrorMessage{},
		&azbatch.EvaluatePoolAutoScaleContent{},
		&azbatch.ExitCodeMapping{},
		&azbatch.ExitCodeRangeMapping{},
		&azbatch.ExitConditions{},
		&azbatch.ExitOptions{},
		&azbatch.FileProperties{},
		&azbatch.OutputFileUploadHeader{},
		&azbatch.VMImageReference{},
		&azbatch.InboundEndpoint{},
		&azbatch.InboundNATPool{},
		&azbatch.InstanceViewStatus{},
		&azbatch.Job{},
		&azbatch.JobConstraints{},
		&azbatch.JobExecutionInfo{},
		&azbatch.JobListResult{},
		&azbatch.JobManagerTask{},
		&azbatch.JobNetworkConfiguration{},
		&azbatch.JobPreparationAndReleaseTaskStatus{},
		&azbatch.JobPreparationAndReleaseTaskStatusListResult{},
		&azbatch.JobPreparationTask{},
		&azbatch.JobPreparationTaskExecutionInfo{},
		&azbatch.JobReleaseTask{},
		&azbatch.JobReleaseTaskExecutionInfo{},
		&azbatch.JobSchedule{},
		&azbatch.JobScheduleConfiguration{},
		&azbatch.JobScheduleExecutionInfo{},
		&azbatch.JobScheduleListResult{},
		&azbatch.JobScheduleStatistics{},
		&azbatch.JobSchedulingError{},
		&azbatch.JobSpecification{},
		&azbatch.JobStatistics{},
		&azbatch.LinuxUserConfiguration{},
		&azbatch.ListPoolNodeCountsResult{},
		&azbatch.ManagedDisk{},
		&azbatch.MetadataItem{},
		&azbatch.MountConfiguration{},
		&azbatch.MultiInstanceSettings{},
		&azbatch.NFSMountConfiguration{},
		&azbatch.NameValuePair{},
		&azbatch.NetworkConfiguration{},
		&azbatch.NetworkSecurityGroupRule{},
		&azbatch.Node{},
		&azbatch.NodeAgentInfo{},
		&azbatch.NodeCounts{},
		&azbatch.NodeEndpointConfiguration{},
		&azbatch.NodeError{},
		&azbatch.NodeFile{},
		&azbatch.NodeFileListResult{},
		&azbatch.NodeIdentityReference{},
		&azbatch.NodeInfo{},
		&azbatch.NodeListResult{},
		&azbatch.NodePlacementConfiguration{},
		&azbatch.NodeRemoteLoginSettings{},
		&azbatch.NodeVMExtension{},
		&azbatch.NodeVMExtensionListResult{},
		&azbatch.OSDisk{},
		&azbatch.OutputFile{},
		&azbatch.OutputFileBlobContainerDestination{},
		&azbatch.OutputFileDestination{},
		&azbatch.OutputFileUploadConfig{},
		&azbatch.Pool{},
		&azbatch.PoolEndpointConfiguration{},
		&azbatch.PoolIdentity{},
		&azbatch.PoolInfo{},
		&azbatch.PoolListResult{},
		&azbatch.PoolNodeCounts{},
		&azbatch.PoolResourceStatistics{},
		&azbatch.PoolSpecification{},
		&azbatch.PoolStatistics{},
		&azbatch.PublicIPAddressConfiguration{},
		&azbatch.RebootNodeContent{},
		&azbatch.RecentJob{},
		&azbatch.ReimageNodeContent{},
		&azbatch.RemoveNodeContent{},
		&azbatch.ReplacePoolContent{},
		&azbatch.ResizeError{},
		&azbatch.ResizePoolContent{},
		&azbatch.ResourceFile{},
		&azbatch.RollingUpgradePolicy{},
		&azbatch.SecurityProfile{},
		&azbatch.ServiceArtifactReference{},
		&azbatch.StartTask{},
		&azbatch.StartTaskInfo{},
		&azbatch.Subtask{},
		&azbatch.SupportedImage{},
		&azbatch.Task{},
		&azbatch.TaskCreateResult{},
		&azbatch.TaskConstraints{},
		&azbatch.TaskContainerExecutionInfo{},
		&azbatch.TaskContainerSettings{},
		&azbatch.TaskCounts{},
		&azbatch.TaskCountsResult{},
		&azbatch.TaskDependencies{},
		&azbatch.TaskExecutionInfo{},
		&azbatch.TaskFailureInfo{},
		&azbatch.TaskGroup{},
		&azbatch.TaskIDRange{},
		&azbatch.TaskInfo{},
		&azbatch.TaskListResult{},
		&azbatch.TaskListSubtasksResult{},
		&azbatch.TaskSchedulingPolicy{},
		&azbatch.TaskSlotCounts{},
		&azbatch.TaskStatistics{},
		&azbatch.TerminateJobContent{},
		&azbatch.UEFISettings{},
		&azbatch.UpdateJobContent{},
		&azbatch.UpdateJobScheduleContent{},
		&azbatch.UpdateNodeUserContent{},
		&azbatch.UpdatePoolContent{},
		&azbatch.UpgradePolicy{},
		&azbatch.UploadNodeLogsContent{},
		&azbatch.UploadNodeLogsResult{},
		&azbatch.UserAccount{},
		&azbatch.UserAssignedIdentity{},
		&azbatch.UserIdentity{},
		&azbatch.VMDiskSecurityProfile{},
		&azbatch.VMExtension{},
		&azbatch.VMExtensionInstanceView{},
		&azbatch.VirtualMachineConfiguration{},
		&azbatch.VirtualMachineInfo{},
		&azbatch.WindowsConfiguration{},
		&azbatch.WindowsUserConfiguration{},
	} {
		require.Error(t, model.UnmarshalJSON([]byte{}))
		v := reflect.ValueOf(model).Elem()
		for i := 0; i < v.Type().NumField(); i++ {
			f := v.Field(i)
			switch f.Type().String() {
			case "*bool":
				f.Set(reflect.ValueOf(to.Ptr(true)))
			case "*float32":
				f.Set(reflect.ValueOf(to.Ptr(float32(1))))
			case "*int32":
				f.Set(reflect.ValueOf(to.Ptr(int32(1))))
			case "*int64":
				f.Set(reflect.ValueOf(to.Ptr(int64(1))))
			case "*string":
				f.Set(reflect.ValueOf(to.Ptr("...")))
			}
		}
		b, err := model.MarshalJSON()
		require.NoError(t, err)
		require.NoError(t, model.UnmarshalJSON(b))
	}
}

func TestTask(t *testing.T) {
	client, poolID := createDefaultPool(t)
	jid := randomString(t)
	cj, err := client.CreateJob(ctx, azbatch.CreateJobContent{
		ID:                   to.Ptr(jid),
		AllTasksCompleteMode: to.Ptr(azbatch.AllTasksCompleteModeTerminateJob),
		PoolInfo:             &azbatch.PoolInfo{PoolID: to.Ptr(poolID)},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, cj)

	t.Run("Replace", func(t *testing.T) {
		client := record(t)
		jid := randomString(t)
		cj, err := client.CreateJob(ctx, azbatch.CreateJobContent{
			ID:       to.Ptr(jid),
			PoolInfo: &azbatch.PoolInfo{PoolID: to.Ptr(poolID)},
		}, nil)
		require.NoError(t, err)
		require.NotNil(t, cj)
		tid := randomString(t)
		ct, err := client.CreateTask(ctx, jid, azbatch.CreateTaskContent{
			CommandLine: to.Ptr("/bin/sh -c 'sleep 300'"),
			ID:          to.Ptr(tid),
		}, nil)
		require.NoError(t, err)
		require.NotNil(t, ct)

		jtc, err := client.GetJobTaskCounts(ctx, jid, nil)
		require.NoError(t, err)
		require.NotNil(t, jtc)

		rt, err := client.ReplaceTask(ctx, jid, tid, azbatch.Task{
			Constraints: &azbatch.TaskConstraints{
				MaxTaskRetryCount: to.Ptr(int32(1)),
				MaxWallClockTime:  to.Ptr("PT1H"),
				RetentionTime:     to.Ptr("PT2H"),
			},
		}, nil)
		require.NoError(t, err)
		require.NotNil(t, rt)

		tt, err := client.TerminateTask(ctx, jid, tid, nil)
		require.NoError(t, err)
		require.NotNil(t, tt)

		ret, err := client.ReactivateTask(ctx, jid, tid, nil)
		require.NoError(t, err)
		require.NotNil(t, ret)
	})

	tid := randomString(t)
	ctc, err := client.CreateTaskCollection(ctx, jid, azbatch.TaskGroup{
		Values: []azbatch.CreateTaskContent{
			{
				CommandLine: to.Ptr("/bin/sh -c 'echo done > $AZ_BATCH_TASK_DIR/task.txt'"),
				ID:          to.Ptr(tid),
			},
		},
	}, nil)
	require.NoError(t, err)
	require.NotNil(t, ctc)

	for tasks := client.NewListTasksPager(jid, nil); tasks.More(); {
		p, err := tasks.NextPage(ctx)
		require.NoError(t, err)
		for _, task := range p.Value {
			if task.ID != nil && *task.ID == tid {
				t.Cleanup(func() {
					dt, err := client.DeleteTask(ctx, jid, *task.ID, nil)
					require.NoError(t, err)
					require.NotNil(t, dt)
				})
				break
			}
		}
	}

	for subtasks := client.NewListSubTasksPager(jid, tid, nil); subtasks.More(); {
		_, err := subtasks.NextPage(ctx)
		require.NoError(t, err)
	}

	_ = firstReadyNode(t, client, poolID)
	var state azbatch.TaskState
	_, err = poll(
		func() azbatch.Task {
			gt, err := client.GetTask(ctx, jid, tid, nil)
			require.NoError(t, err)
			return gt.Task
		},
		func(task azbatch.Task) bool {
			if task.State != nil {
				state = *task.State
			}
			return state == azbatch.TaskStateCompleted
		},
		5*time.Minute,
	)
	require.NoError(t, err, "task state is %q", state)

	files := client.NewListTaskFilesPager(jid, tid, &azbatch.ListTaskFilesOptions{
		Recursive: to.Ptr(true),
	})
	require.NotNil(t, files)

	var file azbatch.NodeFile
	for files.More() {
		pg, err := files.NextPage(ctx)
		require.NoError(t, err)
		require.NotNil(t, pg)
		for _, file = range pg.Value {
			if file.Name != nil && strings.HasSuffix(*file.Name, "task.txt") {
				props, err := client.GetTaskFileProperties(ctx, jid, tid, *file.Name, nil)
				require.NoError(t, err)
				require.NotNil(t, props)
				break
			}
		}
	}
	require.NotNil(t, file, "didn't find file created by task")

	gtf, err := client.GetTaskFile(ctx, jid, tid, *file.Name, nil)
	require.NoError(t, err)
	require.NotNil(t, gtf)

	dtf, err := client.DeleteTaskFile(ctx, jid, tid, *file.Name, nil)
	require.NoError(t, err)
	require.NotNil(t, dtf)
}
