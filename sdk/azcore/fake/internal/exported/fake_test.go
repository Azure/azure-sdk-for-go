// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package exported

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/internal/shared"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/errorinfo"
	"github.com/stretchr/testify/require"
)

type widget struct {
	Name string
}

type widgets struct {
	NextPage *string
	Widgets  []widget
}

func TestResponder(t *testing.T) {
	respr := Responder[widget]{}
	header := http.Header{}
	header.Set("one", "1")
	header.Set("two", "2")
	thing := widget{Name: "foo"}
	respr.SetResponse(http.StatusOK, thing, &SetResponseOptions{Header: header})
	require.EqualValues(t, thing, respr.GetResponse())
	require.EqualValues(t, http.StatusOK, respr.GetResponseContent().HTTPStatus)
	require.EqualValues(t, header, respr.GetResponseContent().Header)
}

func TestErrorResponder(t *testing.T) {
	req := &http.Request{}

	errResp := ErrorResponder{}
	require.NoError(t, errResp.GetError(req))

	myErr := errors.New("failed")
	errResp.SetError(myErr)
	require.ErrorIs(t, errResp.GetError(req), myErr)

	errResp.SetResponseError(http.StatusBadRequest, "ErrorInvalidWidget")
	var respErr *azcore.ResponseError
	require.ErrorAs(t, errResp.GetError(req), &respErr)
	require.Equal(t, "ErrorInvalidWidget", respErr.ErrorCode)
	require.Equal(t, http.StatusBadRequest, respErr.StatusCode)
	require.NotNil(t, respErr.RawResponse)
	require.Equal(t, req, respErr.RawResponse.Request)
}

func unmarshal[T any](resp *http.Response) (T, error) {
	var t T
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return t, err
	}

	if err := resp.Body.Close(); err != nil {
		return t, err
	}

	err = json.Unmarshal(body, &t)
	return t, err
}

func TestPagerResponder(t *testing.T) {
	req := &http.Request{URL: &url.URL{}}
	req.URL.Scheme = "http"
	req.URL.Host = "fakehost.org"
	req.URL.Path = "/lister"

	pagerResp := PagerResponder[widgets]{}

	require.False(t, pagerResp.More())
	resp, err := pagerResp.Next(req)
	var nre errorinfo.NonRetriable
	require.ErrorAs(t, err, &nre)
	require.Nil(t, resp)

	pagerResp.AddError(errors.New("one"))
	pagerResp.AddPage(http.StatusOK, widgets{
		Widgets: []widget{
			{Name: "foo"},
			{Name: "bar"},
		},
	}, nil)
	pagerResp.AddError(errors.New("two"))
	pagerResp.AddPage(http.StatusOK, widgets{
		Widgets: []widget{
			{Name: "baz"},
		},
	}, nil)
	pagerResp.AddResponseError(http.StatusBadRequest, "ErrorPagerBlewUp")

	pagerResp.InjectNextLinks(req, func(p *widgets, create func() string) {
		p.NextPage = to.Ptr(create())
	})

	iterations := 0
	for pagerResp.More() {
		resp, err := pagerResp.Next(req)
		switch iterations {
		case 0:
			require.Error(t, err)
			require.Equal(t, "one", err.Error())
			require.Nil(t, resp)
		case 1:
			require.NoError(t, err)
			require.NotNil(t, resp)
			page, err := unmarshal[widgets](resp)
			require.NoError(t, err)
			require.NotNil(t, page.NextPage)
			sanitizedNextPage := SanitizePagerPath(*page.NextPage)
			require.NotEqualValues(t, sanitizedNextPage, *page.NextPage)
			require.True(t, strings.HasPrefix(*page.NextPage, sanitizedNextPage))
			require.Equal(t, []widget{{Name: "foo"}, {Name: "bar"}}, page.Widgets)
		case 2:
			require.Error(t, err)
			require.Equal(t, "two", err.Error())
			require.Nil(t, resp)
		case 3:
			require.NoError(t, err)
			require.NotNil(t, resp)
			page, err := unmarshal[widgets](resp)
			require.NoError(t, err)
			require.NotNil(t, page.NextPage)
			require.Equal(t, []widget{{Name: "baz"}}, page.Widgets)
		case 4:
			require.Error(t, err)
			var respErr *azcore.ResponseError
			require.ErrorAs(t, err, &respErr)
			require.Equal(t, "ErrorPagerBlewUp", respErr.ErrorCode)
			require.Equal(t, http.StatusBadRequest, respErr.StatusCode)
			require.Nil(t, resp)
		default:
			t.Fatalf("unexpected case %d", iterations)
		}
		iterations++
	}
	require.Equal(t, 5, iterations)

	// single page with subsequent error
	pagerResp = PagerResponder[widgets]{}

	pagerResp.AddPage(http.StatusOK, widgets{
		Widgets: []widget{
			{Name: "foo"},
			{Name: "bar"},
		},
	}, nil)
	pagerResp.AddError(errors.New("two"))

	pagerResp.InjectNextLinks(req, func(p *widgets, create func() string) {
		p.NextPage = to.Ptr(create())
	})

	iterations = 0
	for pagerResp.More() {
		resp, err := pagerResp.Next(req)
		switch iterations {
		case 0:
			require.NoError(t, err)
			require.NotNil(t, resp)
			page, err := unmarshal[widgets](resp)
			require.NoError(t, err)
			require.NotNil(t, page.NextPage)
			require.Equal(t, []widget{{Name: "foo"}, {Name: "bar"}}, page.Widgets)
		case 1:
			require.Error(t, err)
			require.Nil(t, resp)
		}
		iterations++
	}
	require.EqualValues(t, 2, iterations)

	// single page with subsequent response error
	pagerResp = PagerResponder[widgets]{}

	pagerResp.AddPage(http.StatusOK, widgets{
		Widgets: []widget{
			{Name: "foo"},
			{Name: "bar"},
		},
	}, nil)
	pagerResp.AddResponseError(http.StatusBadRequest, "BadRequest")

	pagerResp.InjectNextLinks(req, func(p *widgets, create func() string) {
		p.NextPage = to.Ptr(create())
	})

	iterations = 0
	for pagerResp.More() {
		resp, err := pagerResp.Next(req)
		switch iterations {
		case 0:
			require.NoError(t, err)
			require.NotNil(t, resp)
			page, err := unmarshal[widgets](resp)
			require.NoError(t, err)
			require.NotNil(t, page.NextPage)
			require.Equal(t, []widget{{Name: "foo"}, {Name: "bar"}}, page.Widgets)
		case 1:
			require.Error(t, err)
			require.Nil(t, resp)
		}
		iterations++
	}
	require.EqualValues(t, 2, iterations)

	// single page
	pagerResp = PagerResponder[widgets]{}

	pagerResp.AddPage(http.StatusOK, widgets{
		Widgets: []widget{
			{Name: "foo"},
			{Name: "bar"},
		},
	}, nil)

	pagerResp.InjectNextLinks(req, func(p *widgets, create func() string) {
		p.NextPage = to.Ptr(create())
	})

	iterations = 0
	for pagerResp.More() {
		resp, err := pagerResp.Next(req)
		if iterations == 0 {
			require.NoError(t, err)
			require.NotNil(t, resp)
			page, err := unmarshal[widgets](resp)
			require.NoError(t, err)
			require.Nil(t, page.NextPage)
			require.Equal(t, []widget{{Name: "foo"}, {Name: "bar"}}, page.Widgets)
		}
		iterations++
	}
	require.EqualValues(t, 1, iterations)
}

func TestPagerResponderUniqueID(t *testing.T) {
	req := &http.Request{URL: &url.URL{}}
	req.URL.Scheme = "http"
	req.URL.Host = "fakehost.org"
	req.URL.Path = "/lister"

	newPager := func(id string) *PagerResponder[widgets] {
		pagerResp := &PagerResponder[widgets]{}
		pagerResp.AddPage(http.StatusOK, widgets{Widgets: []widget{{Name: id + "-1"}}}, nil)
		pagerResp.AddPage(http.StatusOK, widgets{Widgets: []widget{{Name: id + "-2"}}}, nil)
		pagerResp.InjectNextLinks(req, func(p *widgets, create func() string) {
			p.NextPage = to.Ptr(create())
		})
		return pagerResp
	}

	pager1 := newPager("one")
	pager2 := newPager("two")
	require.NotEmpty(t, pager1.ID())
	require.NotEqual(t, pager1.ID(), pager2.ID())

	resp, err := pager1.Next(req)
	require.NoError(t, err)
	page1, err := unmarshal[widgets](resp)
	require.NoError(t, err)
	require.NotNil(t, page1.NextPage)
	nextURL, err := url.Parse(*page1.NextPage)
	require.NoError(t, err)
	require.Equal(t, pager1.ID(), PagerID(nextURL.Path))
	require.Equal(t, "/lister", SanitizePagerPath(nextURL.Path))
	require.Contains(t, nextURL.Path, "/fake_page_"+pager1.ID()+"_1")

	resp, err = pager2.Next(req)
	require.NoError(t, err)
	page2, err := unmarshal[widgets](resp)
	require.NoError(t, err)
	require.NotNil(t, page2.NextPage)
	nextURL2, err := url.Parse(*page2.NextPage)
	require.NoError(t, err)
	require.Equal(t, pager2.ID(), PagerID(nextURL2.Path))
	require.NotEqual(t, PagerID(nextURL.Path), PagerID(nextURL2.Path))
}

func TestSanitizePagerPath(t *testing.T) {
	require.Equal(t, "/lister", SanitizePagerPath("/lister/fake_page_1"))
	require.Equal(t, "/lister", SanitizePagerPath("/lister/fake_page_12_3"))
	require.Equal(t, "/lister/fake_page_name", SanitizePagerPath("/lister/fake_page_name"))
	require.Empty(t, PagerID("/lister/fake_page_1"))
	require.Equal(t, "12", PagerID("/lister/fake_page_12_3"))
	require.Empty(t, PagerID("/lister"))
}

func TestPollerResponder(t *testing.T) {
	req := &http.Request{URL: &url.URL{}}
	req.URL.Scheme = "http"
	req.URL.Host = "fakehost.org"
	req.URL.Path = "/lro"

	pollerResp := PollerResponder[widget]{}

	require.False(t, pollerResp.More())
	resp, err := pollerResp.Next(req)
	var nre errorinfo.NonRetriable
	require.ErrorAs(t, err, &nre)
	require.Nil(t, resp)

	pollerResp.AddNonTerminalResponse(http.StatusOK, nil)
	pollerResp.AddPollingError(errors.New("network glitch"))
	pollerResp.AddNonTerminalResponse(http.StatusOK, nil)
	pollerResp.SetTerminalResponse(http.StatusOK, widget{Name: "dodo"}, nil)

	iterations := 0
	for pollerResp.More() {
		resp, err := pollerResp.Next(req)
		switch iterations {
		case 0:
			require.NoError(t, err)
			require.NotNil(t, resp)
		case 1:
			require.Error(t, err)
			require.Nil(t, resp)
		case 2:
			require.NoError(t, err)
			require.NotNil(t, resp)
		case 3:
			require.NoError(t, err)
			require.NotNil(t, resp)
			w, err := unmarshal[widget](resp)
			require.NoError(t, err)
			require.Equal(t, "dodo", w.Name)
		default:
			t.Fatalf("unexpected case %d", iterations)
		}
		iterations++
	}
	require.Equal(t, 4, iterations)
}

func TestPollerResponderTerminalFailure(t *testing.T) {
	req := &http.Request{URL: &url.URL{}}
	req.URL.Scheme = "http"
	req.URL.Host = "fakehost.org"
	req.URL.Path = "/lro"

	pollerResp := PollerResponder[widget]{}

	require.False(t, pollerResp.More())
	resp, err := pollerResp.Next(req)
	var nre errorinfo.NonRetriable
	require.ErrorAs(t, err, &nre)
	require.Nil(t, resp)

	pollerResp.AddPollingError(errors.New("network glitch"))
	pollerResp.AddNonTerminalResponse(http.StatusOK, nil)
	pollerResp.SetTerminalError(http.StatusConflict, "ErrorConflictingOperation")

	iterations := 0
	for pollerResp.More() {
		resp, err := pollerResp.Next(req)
		switch iterations {
		case 0:
			require.Error(t, err)
			require.Nil(t, resp)
		case 1:
			require.NoError(t, err)
			require.NotNil(t, resp)
		case 2:
			require.Error(t, err)
			require.Nil(t, resp)
			var respErr *azcore.ResponseError
			require.ErrorAs(t, err, &respErr)
			require.Equal(t, "ErrorConflictingOperation", respErr.ErrorCode)
			require.Equal(t, http.StatusConflict, respErr.StatusCode)
			require.Equal(t, req, respErr.RawResponse.Request)
		default:
			t.Fatalf("unexpected case %d", iterations)
		}
		iterations++
	}
	require.Equal(t, 3, iterations)
}

func TestNewResponse(t *testing.T) {
	resp, err := NewResponse(ResponseContent{}, nil)
	require.Error(t, err)
	require.Nil(t, resp)

	resp, err = NewResponse(ResponseContent{HTTPStatus: http.StatusNoContent}, nil)
	require.NoError(t, err)
	require.NotNil(t, resp)
	require.EqualValues(t, http.StatusNoContent, resp.StatusCode)
	require.Empty(t, resp.Header)
}

func TestNewErrorResponse(t *testing.T) {
	resp, err := newErrorResponse(0, "", nil)
	require.Error(t, err)
	require.Nil(t, resp)
	const errorCode = "YouCantDoThat"
	resp, err = newErrorResponse(http.StatusForbidden, errorCode, nil)
	require.NoError(t, err)
	require.EqualValues(t, http.StatusForbidden, resp.StatusCode)
	require.EqualValues(t, errorCode, resp.Header.Get(shared.HeaderXMSErrorCode))
}
