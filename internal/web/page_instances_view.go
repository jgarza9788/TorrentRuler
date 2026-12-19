package web

func renderInstances(x *Ctx, w *hw, sti any, v *view) {
	st := sti.(*instancesState)
	v.title = "Instances"
	url := func(page, handler string, id int) string {
		return x.pageURL(page, handler, rv{"id", itoa(id)})
	}
	checked := func(b bool) string {
		if b {
			return "checked"
		}
		return ""
	}
	toggleForm := func(indent, handler string, id int, enabled bool, name string) {
		w.raw(indent)
		w.postForm("", "", url("/Instances/Index", handler, id), func() {
			w.raw("\n" + indent + "    <div class=\"form-check form-switch qf-toggle-switch\">\n" +
				indent + "        <input type=\"checkbox\" class=\"form-check-input\" role=\"switch\"\n" +
				indent + "               " + checked(enabled) + " onchange=\"this.form.submit()\"\n" +
				indent + "               aria-label=\"Enable " + HtmlEncode(name) + "\" />\n" +
				indent + "    </div>\n" + indent)
		})
		w.raw("\n")
	}
	w.raw("\n")
	w.raw("<div class=\"qf-card mb-4\">\n    <div class=\"qf-card-header\">\n        <h2>Data source instances</h2>\n        <div class=\"d-flex align-items-center gap-2\">\n")
	if len(st.instances) > 0 {
		w.raw("                <input type=\"search\" class=\"form-control form-control-sm qf-table-filter\"\n                       data-table-filter placeholder=\"Filter&hellip;\" aria-label=\"Filter instances\" />\n")
		w.raw("                ")
		w.postForm("", "", x.pageURL("/Instances/Index", "TestAll"), func() {
			w.raw("\n                    <button type=\"submit\" class=\"btn btn-sm btn-outline-secondary qf-ico-btn text-nowrap\" aria-label=\"Test all enabled instances\">\n                        <i class=\"ti ti-plug-connected\" aria-hidden=\"true\"></i><span class=\"d-none d-sm-inline\">Test all</span>\n                    </button>\n                ")
		})
		w.raw("\n")
	}
	w.raw("            <a class=\"btn btn-sm btn-primary qf-ico-btn text-nowrap\" aria-label=\"Add instance\" href=\"" + HtmlEncode(x.pageURL("/Instances/Edit", "")) + "\"><i class=\"ti ti-plus\" aria-hidden=\"true\"></i><span class=\"d-none d-sm-inline\">Add instance</span></a>\n")
	w.raw("        </div>\n    </div>\n    <div class=\"qf-card-body p-0\">\n")
	if len(st.instances) == 0 {
		w.raw("            ")
		w.emptyState("plug-connected", "No instances yet", "torrentruler needs at least one qBittorrent instance to act on; add media servers and history sources to use their data in rules.", sp("Add your first instance"), sp(x.pageURL("/Instances/Edit", "")))
		w.raw("\n")
	} else {
		w.raw("            <div class=\"d-none d-md-block qf-table-wrap\">\n                <table class=\"table table-sm align-middle mb-0\">\n                    <thead>\n                    <tr>\n                        <th>Enabled</th>\n                        <th>Name</th>\n                        <th>Type</th>\n                        <th>Base URL</th>\n                        <th>Last connection test</th>\n                        <th class=\"text-end\">Actions</th>\n                    </tr>\n                    </thead>\n                    <tbody>\n")
		for _, inst := range st.instances {
			id := inst.ID
			name := HtmlEncode(inst.Name)
			base := HtmlEncode(inst.BaseURL)
			w.raw("                        <tr>\n                            <td>\n")
			toggleForm("                                ", "ToggleEnabled", id, inst.Enabled, inst.Name)
			w.raw("                            </td>\n")
			w.raw("                            <td class=\"fw-medium\">" + name + "</td>\n")
			w.raw("                            <td class=\"text-secondary\">" + inst.SourceType.String() + "</td>\n")
			w.raw("                            <td>\n                                <span class=\"d-inline-flex align-items-center gap-1 qf-url-cell\">\n")
			w.raw("                                    <span class=\"qf-muted-mono text-secondary text-truncate\" title=\"" + base + "\">" + base + "</span>\n")
			w.raw("                                    <a href=\"" + base + "\" target=\"_blank\" rel=\"noopener noreferrer\" class=\"qf-icon-link\"\n                                       aria-label=\"Open " + name + " in a new tab\" title=\"Open in a new tab\"><i class=\"ti ti-external-link\" aria-hidden=\"true\"></i></a>\n")
			w.raw("                                </span>\n                            </td>\n                            <td>\n                                <div class=\"d-flex align-items-start gap-2\">\n")
			w.raw("                                    ")
			w.postForm("", " hx-post=\"?handler=TestConnection&id="+itoa(id)+"\" hx-target=\"#instance-status-"+itoa(id)+"\" hx-swap=\"outerHTML\"", url("/Instances/Index", "TestConnection", id), func() {
				w.raw("\n                                        <button type=\"submit\" class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" aria-label=\"Test connection to " + name + "\"><i class=\"ti ti-refresh\" aria-hidden=\"true\"></i>Test</button>\n                                    ")
			})
			w.raw("\n                                    ")
			w.instanceStatus(inst)
			w.raw("\n")
			w.raw("                                </div>\n                            </td>\n                            <td class=\"text-end text-nowrap\">\n")
			w.raw("                                <a class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" href=\"" + HtmlEncode(url("/Instances/Edit", "", id)) + "\"><i class=\"ti ti-pencil\" aria-hidden=\"true\"></i>Edit</a>\n                                ")
			w.postForm("", " class=\"d-inline\" data-confirm=\"Delete instance &quot;"+name+"&quot;? Rules targeting it will stop matching anything on it.\" data-confirm-ok=\"Delete\"", url("/Instances/Index", "DeleteInstance", id), func() {
				w.raw("\n                                    <button type=\"submit\" class=\"btn btn-sm btn-outline-danger qf-ico-btn\"><i class=\"ti ti-trash\" aria-hidden=\"true\"></i>Delete</button>\n                                ")
			})
			w.raw("\n")
			w.raw("                            </td>\n                        </tr>\n")
		}
		w.raw("                    </tbody>\n                </table>\n            </div>\n            <div class=\"d-md-none qf-row-card-list\">\n")
		for _, inst := range st.instances {
			id := inst.ID
			name := HtmlEncode(inst.Name)
			base := HtmlEncode(inst.BaseURL)
			w.raw("                <div class=\"qf-row-card\">\n                    <div class=\"qf-row-card-top\">\n")
			toggleForm("                        ", "ToggleEnabled", id, inst.Enabled, inst.Name)
			w.raw("                        <span class=\"qf-row-card-title flex-grow-1\">" + name + "</span>\n")
			w.raw("                        <div class=\"dropdown qf-row-card-actions\">\n                            <button class=\"btn btn-sm btn-outline-secondary border-0\" type=\"button\"\n")
			w.raw("                                    data-bs-toggle=\"dropdown\" aria-expanded=\"false\" aria-label=\"Actions for " + name + "\">\n")
			w.raw("                                <i class=\"ti ti-dots-vertical\" aria-hidden=\"true\"></i>\n                            </button>\n                            <ul class=\"dropdown-menu dropdown-menu-end\">\n")
			w.raw("                                <li><a class=\"dropdown-item\" href=\"" + HtmlEncode(url("/Instances/Edit", "", id)) + "\"><i class=\"ti ti-pencil me-2\" aria-hidden=\"true\"></i>Edit</a></li>\n")
			w.raw("                                <li><a class=\"dropdown-item\" href=\"" + base + "\" target=\"_blank\" rel=\"noopener noreferrer\"><i class=\"ti ti-external-link me-2\" aria-hidden=\"true\"></i>Open in new tab</a></li>\n")
			w.raw("                                <li><hr class=\"dropdown-divider\" /></li>\n                                <li>\n")
			w.raw("                                    ")
			w.postForm("", " data-confirm=\"Delete instance &quot;"+name+"&quot;? Rules targeting it will stop matching anything on it.\" data-confirm-ok=\"Delete\"", url("/Instances/Index", "DeleteInstance", id), func() {
				w.raw("\n                                        <button type=\"submit\" class=\"dropdown-item text-danger\"><i class=\"ti ti-trash me-2\" aria-hidden=\"true\"></i>Delete</button>\n                                    ")
			})
			w.raw("\n")
			w.raw("                                </li>\n                            </ul>\n                        </div>\n                    </div>\n                    <dl class=\"qf-row-card-meta\">\n")
			w.raw("                        <dt>Type</dt><dd>" + inst.SourceType.String() + "</dd>\n")
			w.raw("                        <dt>Base URL</dt><dd class=\"qf-muted-mono text-secondary\" title=\"" + base + "\">" + base + "</dd>\n")
			w.raw("                    </dl>\n                    <div class=\"d-flex align-items-start gap-2 mt-2\">\n")
			w.raw("                        ")
			w.postForm("", " hx-post=\"?handler=TestConnection&id="+itoa(id)+"\" hx-target=\"next .qf-conn-status\" hx-swap=\"outerHTML\"", url("/Instances/Index", "TestConnection", id), func() {
				w.raw("\n                            <button type=\"submit\" class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" aria-label=\"Test connection to " + name + "\"><i class=\"ti ti-refresh\" aria-hidden=\"true\"></i>Test</button>\n                        ")
			})
			w.raw("\n                        ")
			w.instanceStatus(inst)
			w.raw("\n")
			w.raw("                    </div>\n                </div>\n")
		}
		w.raw("            </div>\n")
	}
	w.raw("    </div>\n</div>\n\n<div class=\"qf-card\">\n    <div class=\"qf-card-header\">\n        <h2>Storage paths</h2>\n        <div class=\"d-flex align-items-center gap-2\">\n")
	if len(st.storagePaths) > 0 {
		w.raw("                <input type=\"search\" class=\"form-control form-control-sm qf-table-filter\"\n                       data-table-filter placeholder=\"Filter&hellip;\" aria-label=\"Filter storage paths\" />\n")
	}
	w.raw("            <a class=\"btn btn-sm btn-primary qf-ico-btn text-nowrap\" aria-label=\"Add storage path\" href=\"" + HtmlEncode(x.pageURL("/Instances/EditStoragePath", "")) + "\"><i class=\"ti ti-plus\" aria-hidden=\"true\"></i><span class=\"d-none d-sm-inline\">Add storage path</span></a>\n")
	w.raw("        </div>\n    </div>\n    <div class=\"qf-card-body p-0\">\n")
	if len(st.storagePaths) == 0 {
		w.raw("            ")
		w.emptyState("folder", "No storage paths monitored", "Add a folder or drive to watch its free space and use storage.<name>.* fields in rules.", sp("Add a storage path"), sp(x.pageURL("/Instances/EditStoragePath", "")))
		w.raw("\n")
	} else {
		w.raw("            <div class=\"d-none d-md-block qf-table-wrap\">\n                <table class=\"table table-sm align-middle mb-0\">\n                    <thead>\n                    <tr>\n                        <th>Enabled</th>\n                        <th>Name</th>\n                        <th>Path</th>\n                        <th>Disk usage</th>\n                        <th>Folder size</th>\n                        <th class=\"text-end\">Actions</th>\n                    </tr>\n                    </thead>\n                    <tbody>\n")
		for _, p := range st.storagePaths {
			id := p.ID
			usage := st.usage[p.ID]
			name := HtmlEncode(p.Name)
			path := HtmlEncode(p.Path)
			w.raw("                        <tr>\n                            <td>\n")
			toggleForm("                                ", "ToggleStoragePath", id, p.Enabled, p.Name)
			w.raw("                            </td>\n")
			w.raw("                            <td class=\"fw-medium\">" + name + "</td>\n")
			w.raw("                            <td class=\"qf-muted-mono text-secondary text-truncate\" style=\"max-width: 260px;\" title=\"" + path + "\">" + path + "</td>\n")
			w.raw("                            <td style=\"min-width: 12rem;\">")
			w.storageUsage(usage)
			w.raw("</td>\n                            <td>")
			w.folderSize(usage, p.FolderSizeScanIntervalMinutes)
			w.raw("</td>\n")
			w.raw("                            <td class=\"text-end text-nowrap\">\n")
			w.raw("                                ")
			w.postForm("", " class=\"d-inline\"", url("/Instances/Index", "ScanStorage", id), func() {
				w.raw("\n                                    <button type=\"submit\" class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" aria-label=\"Scan " + name + " now\"><i class=\"ti ti-scan\" aria-hidden=\"true\"></i>Scan now</button>\n                                ")
			})
			w.raw("\n                                <a class=\"btn btn-sm btn-outline-secondary qf-ico-btn\" href=\"" + HtmlEncode(url("/Instances/EditStoragePath", "", id)) + "\"><i class=\"ti ti-pencil\" aria-hidden=\"true\"></i>Edit</a>\n                                ")
			w.postForm("", " class=\"d-inline\" data-confirm=\"Delete storage path &quot;"+name+"&quot;? Rules using storage."+name+".* will fail to compile.\" data-confirm-ok=\"Delete\"", url("/Instances/Index", "DeleteStoragePath", id), func() {
				w.raw("\n                                    <button type=\"submit\" class=\"btn btn-sm btn-outline-danger qf-ico-btn\"><i class=\"ti ti-trash\" aria-hidden=\"true\"></i>Delete</button>\n                                ")
			})
			w.raw("\n")
			w.raw("                            </td>\n                        </tr>\n")
		}
		w.raw("                    </tbody>\n                </table>\n            </div>\n            <div class=\"d-md-none qf-row-card-list\">\n")
		for _, p := range st.storagePaths {
			id := p.ID
			usage := st.usage[p.ID]
			name := HtmlEncode(p.Name)
			path := HtmlEncode(p.Path)
			w.raw("                <div class=\"qf-row-card\">\n                    <div class=\"qf-row-card-top\" style=\"padding-right: 0;\">\n")
			toggleForm("                        ", "ToggleStoragePath", id, p.Enabled, p.Name)
			w.raw("                        <span class=\"qf-row-card-title flex-grow-1\">" + name + "</span>\n")
			w.raw("                    </div>\n                    <dl class=\"qf-row-card-meta\">\n")
			w.raw("                        <dt>Path</dt><dd class=\"qf-muted-mono text-secondary\" title=\"" + path + "\">" + path + "</dd>\n")
			w.raw("                        <dt>Disk</dt><dd>")
			w.storageUsage(usage)
			w.raw("</dd>\n                        <dt>Folder</dt><dd>")
			w.folderSize(usage, p.FolderSizeScanIntervalMinutes)
			w.raw("</dd>\n")
			w.raw("                    </dl>\n                    <div class=\"d-flex gap-2 mt-2\">\n")
			w.raw("                        ")
			w.postForm("", " class=\"flex-grow-1\"", url("/Instances/Index", "ScanStorage", id), func() {
				w.raw("\n                            <button type=\"submit\" class=\"btn btn-sm btn-outline-secondary qf-ico-btn w-100\"><i class=\"ti ti-scan\" aria-hidden=\"true\"></i>Scan now</button>\n                        ")
			})
			w.raw("\n                        <a class=\"btn btn-sm btn-outline-secondary qf-ico-btn flex-grow-1\" href=\"" + HtmlEncode(url("/Instances/EditStoragePath", "", id)) + "\"><i class=\"ti ti-pencil\" aria-hidden=\"true\"></i>Edit</a>\n                        ")
			w.postForm("", " class=\"flex-grow-1\" data-confirm=\"Delete storage path &quot;"+name+"&quot;? Rules using storage."+name+".* will fail to compile.\" data-confirm-ok=\"Delete\"", url("/Instances/Index", "DeleteStoragePath", id), func() {
				w.raw("\n                            <button type=\"submit\" class=\"btn btn-sm btn-outline-danger qf-ico-btn w-100\"><i class=\"ti ti-trash\" aria-hidden=\"true\"></i>Delete</button>\n                        ")
			})
			w.raw("\n")
			w.raw("                    </div>\n                </div>\n")
		}
		w.raw("            </div>\n")
	}
	w.raw("    </div>\n</div>\n")
}
