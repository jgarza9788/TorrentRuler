package web

import (
	"strings"
)

// idPages are the pages whose template is "{id:int?}".
var idPages = map[string]bool{
	"/Settings/EditPathMapping": true, "/Instances/EditStoragePath": true,
	"/Instances/Edit": true, "/Rules/Edit": true,
}

// rv is one route value given to link generation (asp-route-*), in order.
type rv struct{ k, v string }

// pageURL is IUrlHelper.Page(pageName, handler, values): the page's route with its {id}
// parameter filled (from values, or the ambient id when linking to the current page), the
// remaining values then the handler as the query string.
func (x *Ctx) pageURL(page, handler string, values ...rv) string {
	p := &pageDef{route: page, segs: strings.Split(strings.TrimPrefix(page, "/"), "/"), idParam: idPages[page]}
	if handler != "" {
		values = append(values, rv{"handler", handler})
	}
	path := "/" + strings.Join(p.segs, "/")
	if len(p.segs) > 0 && p.segs[len(p.segs)-1] == "Index" && !p.idParam {
		path = "/" + strings.Join(p.segs[:len(p.segs)-1], "/")
	}
	var query []rv
	idDone := false
	for _, v := range values {
		if p.idParam && strings.EqualFold(v.k, "id") && !idDone {
			idDone = true
			if v.v != "" {
				path += "/" + urlEncodeQuery(v.v)
			}
			continue
		}
		if v.v == "" {
			continue
		}
		query = append(query, v)
	}
	if p.idParam && !idDone && x.page == page {
		if id, ok := x.routeVals["id"]; ok && id != "" {
			path += "/" + urlEncodeQuery(id)
		}
	}
	if len(query) > 0 {
		var b strings.Builder
		for i, q := range query {
			if i == 0 {
				b.WriteByte('?')
			} else {
				b.WriteByte('&')
			}
			b.WriteString(urlEncodeQuery(q.k))
			b.WriteByte('=')
			b.WriteString(urlEncodeQuery(q.v))
		}
		path += b.String()
	}
	return path
}
