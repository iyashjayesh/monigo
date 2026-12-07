/*
 * Functions page renderer.
 *
 * Replaces functionTrace.js's list half. /function returns a map of
 * qualified name -> current totals, so this page shows totals: four data
 * columns, not the design's seven.
 *
 * CALLS, P50, P95 and TREND are absent because FunctionMetrics records
 * cumulative values and no per-function time series. Percentiles need a
 * histogram or reservoir per function; a trend needs samples over time.
 * Neither can be derived from what this endpoint returns, so the columns are
 * removed rather than rendered empty -- an empty column reads as "loading".
 */
document.addEventListener('DOMContentLoaded', () => {
    'use strict';

    // ------------------------------------------------------------ transport

    function getApiKey() {
        const params = new URLSearchParams(window.location.search);
        return params.get('api_key') || window.MONIGO_API_KEY || null;
    }

    function authenticatedFetch(url, options = {}) {
        const key = getApiKey();
        if (!key) {
            return fetch(url, options);
        }
        const headers = Object.assign({}, options.headers, { 'X-API-Key': key });
        return fetch(url, Object.assign({}, options, { headers }));
    }

    // --------------------------------------------------------------- format

    function set(id, text) {
        const el = document.getElementById(id);
        if (el) {
            el.textContent = text;
        }
    }

    // execution_time is nanoseconds (time.Duration marshalled as an integer).
    function formatDuration(ns) {
        if (!isFinite(ns) || ns < 0) {
            return '—';
        }
        if (ns < 1000) {
            return ns + 'ns';
        }
        if (ns < 1e6) {
            return trim((ns / 1000).toFixed(2)) + 'µs';
        }
        if (ns < 1e9) {
            return trim((ns / 1e6).toFixed(2)) + 'ms';
        }
        return trim((ns / 1e9).toFixed(2)) + 's';
    }

    function formatBytes(bytes) {
        if (!isFinite(bytes)) {
            return '—';
        }
        if (bytes === 0) {
            return '0';
        }
        const units = ['B', 'KB', 'MB', 'GB'];
        let v = Math.abs(bytes);
        let i = 0;
        while (v >= 1024 && i < units.length - 1) {
            v /= 1024;
            i++;
        }
        return (bytes < 0 ? '-' : '') + trim(v.toFixed(2)) + ' ' + units[i];
    }

    function trim(s) {
        return String(s).replace(/\.00$/, '');
    }

    function formatWhen(iso) {
        const t = Date.parse(iso);
        if (!isFinite(t)) {
            return '—';
        }
        const secs = Math.round((Date.now() - t) / 1000);
        if (secs < 0) {
            return 'just now';
        }
        if (secs < 60) {
            return secs + 's ago';
        }
        if (secs < 3600) {
            return Math.floor(secs / 60) + 'm ago';
        }
        if (secs < 86400) {
            return Math.floor(secs / 3600) + 'h ago';
        }
        return Math.floor(secs / 86400) + 'd ago';
    }

    // "main.highCPUUsage" -> package "main", name "highCPUUsage". The design
    // shows them as separate tones in one cell.
    function splitName(qualified) {
        const i = String(qualified).lastIndexOf('.');
        return i < 0
            ? { pkg: '', name: qualified }
            : { pkg: qualified.slice(0, i), name: qualified.slice(i + 1) };
    }

    // ---------------------------------------------------------------- state

    const state = {
        rows: [],
        filter: '',
        sort: 'exec',
        timer: null,
        openFor: null,
        // Flame graphs, keyed "<function>|<mem|cpu>". The table is rebuilt on
        // every poll, so anything held only in the DOM -- the fetched tree, the
        // zoom -- would be lost every 15 seconds. Kept here instead.
        flames: {},
        flameKind: {}, // function -> 'mem' | 'cpu'; memory unless chosen
        flameZoom: {}, // flame key -> frame names from the root to the zoomed frame
    };

    const SORTS = {
        exec: (a, b) => b.exec - a.exec,
        calls: (a, b) => b.calls - a.calls,
        p95: (a, b) => b.p95 - a.p95,
        mem: (a, b) => b.mem - a.mem,
        gor: (a, b) => b.gor - a.gor,
        last: (a, b) => b.lastMs - a.lastMs,
        name: (a, b) => a.qualified.localeCompare(b.qualified),
    };

    function toRows(payload) {
        return Object.entries(payload || {}).map(([qualified, m]) => {
            const parts = splitName(qualified);
            return {
                qualified,
                pkg: parts.pkg,
                name: parts.name,
                exec: Number(m.execution_time) || 0,
                calls: Number(m.call_count) || 0,
                p50: Number(m.approximate_p50_ns) || 0,
                p95: Number(m.approximate_p95_ns) || 0,
                // False until enough calls have been seen for a percentile to
                // be a summary rather than an anecdote.
                percentilesReliable: m.percentiles_reliable === true,
                mem: Number(m.memory_usage) || 0,
                // Profiling runs on one call in SamplingRate (100 by default),
                // so most functions have never had their allocation measured.
                // Without this an unmeasured function is indistinguishable from
                // one that allocated nothing.
                memSampled: m.memory_usage_sampled === true,
                gor: Number(m.goroutine_count) || 0,
                last: m.function_last_ran_at,
                lastMs: Date.parse(m.function_last_ran_at) || 0,
                // Empty unless a profile was actually written for this call.
                hasProfile: Boolean(m.cpu_profile_file_path || m.mem_profile_file_path),
            };
        });
    }

    // ---------------------------------------------------------------- table

    function render() {
        const host = document.getElementById('mg-fn-rows');
        const tpl = document.getElementById('mg-fn-row-tpl');
        const empty = document.getElementById('mg-fn-empty');
        if (!host || !tpl) {
            return;
        }

        const q = state.filter.trim().toLowerCase();
        const visible = state.rows
            .filter(r => !q || r.qualified.toLowerCase().includes(q))
            .sort(SORTS[state.sort] || SORTS.exec);

        // Rebuilding the rows drops keyboard focus. If it was in the flame
        // graph, ask renderFlame to put it back, or every poll would strand a
        // keyboard user at the top of the page.
        const active = document.activeElement;
        if (state.openFor && active && active.closest && active.closest('.mg-flame-svg')) {
            state.flameRefocus = flameKey(state.openFor, state.flameKind[state.openFor] || 'mem');
        }

        host.textContent = '';
        visible.forEach(r => {
            const node = tpl.content.firstElementChild.cloneNode(true);
            const row = node.querySelector('.mg-fn-row');
            const detail = node.querySelector('.mg-fn-detail');

            node.querySelector('.mg-fn-name').textContent = r.name;
            node.querySelector('.mg-fn-pkg').textContent = r.pkg;
            node.querySelector('.mg-fn-exec').textContent = formatDuration(r.exec);
            node.querySelector('.mg-fn-calls').textContent =
                r.calls ? r.calls.toLocaleString() : '—';

            /*
             * A percentile over a handful of calls is the slowest of a handful,
             * not a percentile. Below the server's floor these read em dash
             * rather than a number, for the same reason the runtime chart
             * refuses to draw a trend through two points.
             *
             * The tilde is not decoration: the value is a bucket upper bound,
             * so "~4ms" means "at most 4ms".
             */
            const p50 = node.querySelector('.mg-fn-p50');
            const p95 = node.querySelector('.mg-fn-p95');
            if (r.percentilesReliable) {
                p50.textContent = '~' + formatDuration(r.p50);
                p95.textContent = '~' + formatDuration(r.p95);
                p50.title = p95.title = 'Approximate: upper bound of the bucket this quantile falls in';
            } else {
                p50.textContent = '—';
                p95.textContent = '—';
                p50.title = p95.title = 'Too few calls yet for a percentile to mean anything';
            }

            const memCell = node.querySelector('.mg-fn-mem');
            memCell.textContent = r.memSampled ? formatBytes(r.mem) : '—';
            memCell.title = r.memSampled
                ? 'Heap delta around the last sampled call'
                : 'Not sampled yet. Profiling runs on one call in SamplingRate.';
            node.querySelector('.mg-fn-gor').textContent = r.gor;
            const last = node.querySelector('.mg-fn-last');
            last.textContent = formatWhen(r.last);
            last.title = r.last || '';

            row.addEventListener('click', () => toggle(r, row, detail));
            if (state.openFor === r.qualified) {
                openDetail(r, row, detail);
            }
            host.appendChild(node);
        });

        if (empty) {
            empty.hidden = visible.length > 0;
            empty.textContent = state.rows.length === 0
                ? 'No traced functions yet. Wrap a call with monigo.TraceFunction to see it here.'
                : `No function matches “${state.filter.trim()}”.`;
        }

        const total = state.rows.length;
        set('mg-fn-count', total
            ? (visible.length === total
                ? `${total} ${total === 1 ? 'function' : 'functions'}`
                : `${visible.length} of ${total}`)
            : '');
    }

    function toggle(r, row, detail) {
        if (!detail.hidden) {
            detail.hidden = true;
            row.setAttribute('aria-expanded', 'false');
            state.openFor = null;
            return;
        }
        state.openFor = r.qualified;
        openDetail(r, row, detail);
    }

    function openDetail(r, row, detail) {
        detail.hidden = false;
        row.setAttribute('aria-expanded', 'true');
        detail.innerHTML = '';

        const grid = document.createElement('div');
        grid.className = 'mg-fn-detailgrid';
        [
            // Every field is the MOST RECENT call: a traced call overwrites the
            // previous values. These said "cumulative", which was the opposite
            // of true and would have had someone reading a single call as a
            // total across all of them.
            ['EXEC TIME', formatDuration(r.exec), 'last call'],
            ['MEMORY Δ',
                r.memSampled ? formatBytes(r.mem) : '—',
                r.memSampled ? 'last sampled call' : 'not sampled yet'],
            ['GOROUTINE Δ', String(r.gor), 'process-wide, around the call'],
            ['LAST RAN', formatWhen(r.last), new Date(r.lastMs).toLocaleString()],
        ].forEach(([label, value, note]) => {
            const cell = document.createElement('div');
            cell.className = 'mg-fn-detailcell';
            cell.innerHTML = '<span class="mg-eyebrow"></span>' +
                '<span class="mg-fn-detailvalue"></span>' +
                '<span class="mg-fn-detailnote"></span>';
            cell.querySelector('.mg-eyebrow').textContent = label;
            cell.querySelector('.mg-fn-detailvalue').textContent = value;
            cell.querySelector('.mg-fn-detailnote').textContent = note;
            grid.appendChild(cell);
        });
        detail.appendChild(grid);

        /*
         * Only when a profile was actually written. Without the guard the
         * flame graph and the link are always present, and always open onto
         *   {"cpu_profile":"Error: Profile file path is empty"}
         * which is worse than saying there is nothing to show.
         *
         * The text report stays below the flame graph: it is the thing you
         * copy into an issue.
         */
        if (r.hasProfile) {
            detail.appendChild(flameSection(r));
            const link = document.createElement('a');
            link.className = 'mg-fn-profile';
            link.href = `/monigo/api/v1/function-details?name=${encodeURIComponent(r.qualified)}&reportType=text`;
            link.target = '_blank';
            link.rel = 'noopener';
            link.textContent = 'Open pprof text report';
            detail.appendChild(link);
        } else {
            const note = document.createElement('span');
            note.className = 'mg-fn-noprofile';
            note.textContent = 'No pprof profile was captured for this call.';
            detail.appendChild(note);
        }
    }

    // ---------------------------------------------------------- flame graph
    //
    // Issue #43. Inline SVG, no library: d3-flame-graph and d3 would nearly
    // double the embedded dashboard (TestEmbeddedPayloadWithinBudget) and could
    // not come from a CDN (the dashboard must work airgapped). A flame graph is
    // nested rectangles; at the depths traced stacks reach it needs nothing
    // more.
    //
    // Memory is the default view. A heap profile always has data; a CPU
    // profile of a call shorter than the profiler's 10ms period usually has
    // none, and the server says so rather than this drawing an empty frame.

    const SVG_NS = 'http://www.w3.org/2000/svg';
    const FLAME_ROW = 18;   // px per stack depth
    const FLAME_WIDTH = 960; // viewBox width; the SVG scales to its container
    const FLAME_CHAR = 6.6;  // approx px per character of the label font
    const FLAME_SERIES = 5;  // --series-1 .. --series-5

    const flameKey = (fn, kind) => fn + '|' + kind;

    function flameSection(r) {
        const kind = state.flameKind[r.qualified] || 'mem';
        const key = flameKey(r.qualified, kind);
        const entry = state.flames[key];

        // A newer call may have written a newer profile, and a failed fetch is
        // worth another try on the next poll. Refetch then, but keep drawing
        // the one we have until it arrives, so a poll never blanks it.
        const stale = entry && entry.status !== 'loading' &&
            (entry.lastMs !== r.lastMs || entry.status === 'error');
        if (!entry || stale) {
            fetchFlame(r, kind);
        }

        const section = document.createElement('section');
        section.className = 'mg-flame';
        section.setAttribute('aria-label', 'Flame graph');

        const head = document.createElement('div');
        head.className = 'mg-flame-head';
        const title = document.createElement('span');
        title.className = 'mg-eyebrow';
        title.textContent = 'FLAME GRAPH';
        head.appendChild(title);
        head.appendChild(flameToggle(r, kind));
        section.appendChild(head);

        const body = state.flames[key];
        if (!body || (body.status === 'loading' && !body.data)) {
            section.appendChild(flameMessage('Loading profile…'));
        } else if (body.status === 'error' && !body.data) {
            section.appendChild(flameMessage('Could not load the profile: ' + body.error));
        } else {
            renderFlame(section, r, kind, body.data);
        }
        return section;
    }

    function flameToggle(r, kind) {
        const group = document.createElement('div');
        group.className = 'mg-range';
        group.setAttribute('role', 'group');
        group.setAttribute('aria-label', 'Profile');
        [['mem', 'Memory'], ['cpu', 'CPU']].forEach(([value, label]) => {
            const b = document.createElement('button');
            b.type = 'button';
            b.className = 'mg-range-seg' + (value === kind ? ' is-active' : '');
            b.setAttribute('aria-pressed', String(value === kind));
            b.textContent = label;
            b.addEventListener('click', e => {
                // The row underneath toggles the panel on click.
                e.stopPropagation();
                state.flameKind[r.qualified] = value;
                render();
            });
            group.appendChild(b);
        });
        return group;
    }

    function fetchFlame(r, kind) {
        const key = flameKey(r.qualified, kind);
        const prev = state.flames[key];
        state.flames[key] = { status: 'loading', lastMs: r.lastMs, data: prev && prev.data };

        const url = '/monigo/api/v1/function-flame?name=' + encodeURIComponent(r.qualified) +
            '&profile=' + kind;
        authenticatedFetch(url)
            .then(res => res.ok ? res.json() : res.text().then(t => {
                throw new Error(t.trim() || ('HTTP ' + res.status));
            }))
            .then(data => {
                state.flames[key] = { status: 'ok', lastMs: r.lastMs, data };
            })
            .catch(err => {
                state.flames[key] = {
                    status: 'error', lastMs: r.lastMs, error: err.message, data: prev && prev.data,
                };
            })
            .then(() => {
                if (state.openFor === r.qualified) {
                    render();
                }
            });
    }

    function flameMessage(text) {
        const p = document.createElement('p');
        p.className = 'mg-flame-note';
        p.textContent = text;
        return p;
    }

    // What the widths mean, in words. A heap profile is the whole process as
    // of the last GC, not this one call -- saying so stops it being misread.
    function flameCaption(data) {
        if (data.sample_type === 'inuse_space') {
            return 'Heap in use by allocation stack · whole process, as of the last GC before this call was profiled';
        }
        if (data.sample_type === 'cpu') {
            return 'CPU time by stack during the profiled call';
        }
        return data.sample_type ? data.sample_type + (data.unit ? ' (' + data.unit + ')' : '') : '';
    }

    function flameValue(v, unit) {
        if (unit === 'bytes') {
            return formatBytes(v);
        }
        if (unit === 'nanoseconds') {
            return formatDuration(v);
        }
        return Number(v).toLocaleString();
    }

    function flamePercent(v, total) {
        return total > 0 ? trim((v / total * 100).toFixed(2)) + '%' : '—';
    }

    // Follow a path of frame names down from the root. A path that no longer
    // fits the tree -- a newer profile without that frame -- stops at the last
    // frame that still exists.
    function resolveZoom(root, names) {
        const trail = [root];
        let node = root;
        for (const name of names || []) {
            const next = (node.children || []).find(c => c.name === name);
            if (!next) {
                break;
            }
            trail.push(next);
            node = next;
        }
        return trail;
    }

    function setZoom(r, kind, trail) {
        const key = flameKey(r.qualified, kind);
        state.flameZoom[key] = trail.slice(1).map(n => n.name);
        // render() rebuilds the panel, which drops keyboard focus. Put it back
        // on the graph so zooming by keyboard does not strand the user.
        state.flameRefocus = key;
        render();
    }

    function renderFlame(section, r, kind, data) {
        const caption = flameCaption(data);
        if (caption) {
            const cap = document.createElement('p');
            cap.className = 'mg-flame-caption';
            cap.textContent = caption + (data.root ? ' · total ' + flameValue(data.total, data.unit) : '');
            section.appendChild(cap);
        }
        if (!data.root) {
            section.appendChild(flameMessage(data.note || 'Nothing to draw.'));
            return;
        }

        const key = flameKey(r.qualified, kind);
        const trail = resolveZoom(data.root, state.flameZoom[key]);
        const focus = trail[trail.length - 1];

        section.appendChild(flameCrumbs(r, kind, trail));

        // Lay out the zoomed frame at full width and everything under it.
        const frames = [];
        let depth = 0;
        (function layout(node, x, d) {
            const w = node.value / focus.value * FLAME_WIDTH;
            if (w < 1) {
                return; // under a pixel: invisible, and there can be thousands
            }
            frames.push({ node, x, w, d });
            depth = Math.max(depth, d);
            let cx = x;
            (node.children || []).forEach(c => {
                layout(c, cx, d + 1);
                cx += c.value / focus.value * FLAME_WIDTH;
            });
        })(focus, 0, 0);

        const height = (depth + 1) * FLAME_ROW;
        const svg = document.createElementNS(SVG_NS, 'svg');
        svg.setAttribute('class', 'mg-flame-svg');
        svg.setAttribute('viewBox', '0 0 ' + FLAME_WIDTH + ' ' + height);
        svg.setAttribute('preserveAspectRatio', 'xMinYMin meet');
        svg.setAttribute('role', 'group');
        svg.setAttribute('aria-label', 'Flame graph of ' + r.qualified + '. Escape zooms out.');

        frames.forEach(f => svg.appendChild(flameFrame(f, data, r, kind, trail)));

        // Escape anywhere in the graph returns to the whole profile.
        svg.addEventListener('keydown', e => {
            if (e.key === 'Escape' && trail.length > 1) {
                e.stopPropagation();
                setZoom(r, kind, [data.root]);
            }
        });
        section.appendChild(svg);

        if (state.flameRefocus === key) {
            state.flameRefocus = null;
            requestAnimationFrame(() => {
                const first = svg.querySelector('.mg-flame-frame');
                if (first) {
                    first.focus();
                }
            });
        }
    }

    function flameFrame(f, data, r, kind, trail) {
        const n = f.node;
        const g = document.createElementNS(SVG_NS, 'g');
        g.setAttribute('class', 'mg-flame-frame');
        g.setAttribute('tabindex', '0');
        g.setAttribute('role', 'button');

        const childSum = (n.children || []).reduce((s, c) => s + c.value, 0);
        const label = n.name + '\n' +
            flameValue(n.value, data.unit) + ' · ' + flamePercent(n.value, data.total) + ' of total' +
            (n.value > childSum ? '\nself ' + flameValue(n.value - childSum, data.unit) : '');
        g.setAttribute('aria-label', label.replace(/\n/g, ', '));

        const title = document.createElementNS(SVG_NS, 'title');
        title.textContent = label;
        g.appendChild(title);

        const rect = document.createElementNS(SVG_NS, 'rect');
        rect.setAttribute('x', f.x.toFixed(2));
        rect.setAttribute('y', String(f.d * FLAME_ROW));
        rect.setAttribute('width', Math.max(f.w - 1, 0.5).toFixed(2));
        rect.setAttribute('height', String(FLAME_ROW - 1));
        rect.setAttribute('rx', '2');
        rect.style.fill = n === data.root ? 'var(--series-6)' : 'var(--series-' + flameColor(n.name) + ')';
        g.appendChild(rect);

        // A label only where it can say something legible.
        const chars = Math.floor((f.w - 8) / FLAME_CHAR);
        if (chars >= 3) {
            const short = shortFrameName(n.name);
            const text = document.createElementNS(SVG_NS, 'text');
            text.setAttribute('x', (f.x + 4).toFixed(2));
            text.setAttribute('y', String(f.d * FLAME_ROW + FLAME_ROW - 6));
            text.textContent = short.length > chars ? short.slice(0, chars - 1) + '…' : short;
            g.appendChild(text);
        }

        // Click or Enter zooms into the frame; on the frame already zoomed
        // into, it steps back out one level.
        const zoom = () => {
            const at = trail.indexOf(n);
            if (at >= 0) {
                setZoom(r, kind, trail.slice(0, Math.max(at, 1)));
                return;
            }
            const path = [];
            (function find(node, acc) {
                if (node === n) {
                    path.push(...acc, node);
                    return true;
                }
                return (node.children || []).some(c => find(c, acc.concat(node)));
            })(data.root, []);
            setZoom(r, kind, path);
        };
        g.addEventListener('click', e => {
            e.stopPropagation();
            zoom();
        });
        g.addEventListener('keydown', e => {
            if (e.key === 'Enter' || e.key === ' ') {
                e.preventDefault();
                e.stopPropagation();
                zoom();
            }
        });
        return g;
    }

    function flameCrumbs(r, kind, trail) {
        const nav = document.createElement('nav');
        nav.className = 'mg-flame-crumbs';
        nav.setAttribute('aria-label', 'Zoom');
        trail.forEach((node, i) => {
            if (i > 0) {
                nav.appendChild(document.createTextNode(' › '));
            }
            const last = i === trail.length - 1;
            const b = document.createElement('button');
            b.type = 'button';
            b.textContent = i === 0 ? 'all' : shortFrameName(node.name);
            b.title = node.name;
            b.disabled = last;
            if (last) {
                b.setAttribute('aria-current', 'true');
            }
            b.addEventListener('click', e => {
                e.stopPropagation();
                setZoom(r, kind, trail.slice(0, i + 1));
            });
            nav.appendChild(b);
        });
        return nav;
    }

    // "github.com/acme/svc/store.(*DB).Query" -> "store.(*DB).Query": the
    // import path is in the tooltip; the label needs the part that differs.
    function shortFrameName(name) {
        const i = String(name).lastIndexOf('/');
        return i < 0 ? name : name.slice(i + 1);
    }

    // Colour by a hash of the name, so a function keeps its colour across
    // renders, zooms and profiles.
    function flameColor(name) {
        let h = 0;
        for (let i = 0; i < name.length; i++) {
            h = (h * 31 + name.charCodeAt(i)) | 0;
        }
        return (Math.abs(h) % FLAME_SERIES) + 1;
    }

    // ----------------------------------------------------------------- csv

    function exportCsv() {
        const q = state.filter.trim().toLowerCase();
        const rows = state.rows
            .filter(r => !q || r.qualified.toLowerCase().includes(q))
            .sort(SORTS[state.sort] || SORTS.exec);

        // Raw values, not the formatted ones: a CSV is for a spreadsheet, and
        // "22.56ms" is not a number to anything that opens it.
        const head = 'function,execution_time_ns,memory_usage_bytes,goroutine_count,last_ran_at';
        const body = rows.map(r => [
            csvCell(r.qualified), r.exec, r.mem, r.gor, csvCell(r.last || ''),
        ].join(','));

        const blob = new Blob([[head, ...body].join('\n') + '\n'], { type: 'text/csv' });
        const url = URL.createObjectURL(blob);
        const a = document.createElement('a');
        a.href = url;
        a.download = 'monigo-functions.csv';
        document.body.appendChild(a);
        a.click();
        a.remove();
        URL.revokeObjectURL(url);
    }

    function csvCell(v) {
        const s = String(v);
        return /[",\n]/.test(s) ? '"' + s.replace(/"/g, '""') + '"' : s;
    }

    // ---------------------------------------------------------------- poll

    function poll() {
        return authenticatedFetch('/monigo/api/v1/function')
            .then(r => {
                if (!r.ok) {
                    throw new Error('function responded ' + r.status);
                }
                return r.json();
            })
            .then(payload => {
                state.rows = toRows(payload);
                render();
            })
            .catch(err => {
                console.error('[monigo] function metrics failed:', err);
                // Rethrown so MG.Poll can escalate to stale, then down.
                throw err;
            });
    }


    function wire() {
        const filter = document.getElementById('mg-fn-filter');
        if (filter) {
            filter.addEventListener('input', () => {
                state.filter = filter.value;
                render();
            });
        }
        const sort = document.getElementById('mg-fn-sort');
        if (sort) {
            sort.addEventListener('change', () => {
                state.sort = sort.value;
                render();
            });
        }
        const csv = document.getElementById('mg-fn-export');
        if (csv) {
            csv.addEventListener('click', exportCsv);
        }

    }

    function init() {
        authenticatedFetch('/monigo/api/v1/service-info')
            .then(r => r.ok ? r.json() : null)
            .then(info => {
                if (info && info.service_name) {
                    set('mg-service-name', info.service_name);
                    set('mg-page-subtitle', 'traced calls · ' + info.service_name);
                }
            })
            .catch(() => { /* the status dot carries the failure */ });

        const year = document.getElementById('mg-footer-year');
        if (year) {
            year.textContent = new Date().getFullYear();
        }

        wire();
        // MG.Poll owns the interval, the LIVE button, the visibility pause and
        // the ok -> stale -> down escalation. Before this, only the Overview
        // had any of that: this page polled on its own timer and would have
        // gone on showing dead numbers with no banner if the service stopped
        // answering.
        MG.Poll.start(poll, 15000);
    }

    init();
});
