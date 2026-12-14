(function (root, factory) {
    'use strict';

    const planner = factory(root);
    if (typeof module === 'object' && module.exports) {
        module.exports = planner;
    } else {
        root.RideHomeRouterPlanner = planner;
    }
})(typeof globalThis !== 'undefined' ? globalThis : this, function (root) {
    'use strict';

    function createPlannerState({ readFingerprint, storage, onChange }) {
        const LEGACY_ACTIVE_SESSION_KEY = 'ride-home-router:active-session-id';
        const ACTIVE_SESSION_KEY = 'ride-home-router:active-session:v2';
        let restoreController = null;
        let restoreFingerprint = null;
        const UNATTRIBUTED_CALCULATION = '\u0000unattributed';
        const calculationFingerprints = new WeakMap();
        let calculationGeneration = 0;

        function trackCalculation(xhr, fingerprint) {
            if (xhr) calculationFingerprints.set(xhr, { fingerprint, generation: calculationGeneration });
        }

        function shouldSwapCalculation(xhr) {
            if (!xhr || !calculationFingerprints.has(xhr)) return true;
            if (calculationFingerprints.get(xhr).generation === calculationGeneration) return true;

            calculationFingerprints.delete(xhr);
            return false;
        }

        function takeCalculationFingerprint(xhr) {
            if (!xhr || !calculationFingerprints.has(xhr)) return UNATTRIBUTED_CALCULATION;

            const calculation = calculationFingerprints.get(xhr);
            calculationFingerprints.delete(xhr);
            return calculation.generation === calculationGeneration
                ? calculation.fingerprint
                : UNATTRIBUTED_CALCULATION;
        }

        function invalidateCalculations() {
            abortRestore();
            calculationGeneration += 1;
        }

        function commitCalculation(xhr, id) {
            return markCalculated(id, takeCalculationFingerprint(xhr));
        }

        let status = 'empty';
        let sessionId = null;
        let savedSessionId = null;
        let calculatedFingerprint = null;

        function saveActiveSession(id, fingerprint) {
            try {
                storage.setItem(ACTIVE_SESSION_KEY, JSON.stringify({ id, fingerprint }));
                storage.removeItem(LEGACY_ACTIVE_SESSION_KEY);
            } catch (e) {}
        }

        function restoreCandidate() {
            let stored = null;
            try {
                stored = JSON.parse(storage.getItem(ACTIVE_SESSION_KEY) || 'null');
            } catch (err) {}
            if (stored && typeof stored.id === 'string' && stored.id) {
                return { id: stored.id, fingerprint: typeof stored.fingerprint === 'string' ? stored.fingerprint : null };
            }

            try {
                const legacyId = storage.getItem(LEGACY_ACTIVE_SESSION_KEY);
                return legacyId ? { id: legacyId, fingerprint: null } : null;
            } catch (err) {}
            return null;
        }

        function clearActiveSession() {
            try {
                storage.removeItem(ACTIVE_SESSION_KEY);
                storage.removeItem(LEGACY_ACTIVE_SESSION_KEY);
            } catch (e) {}
        }

        function abortRestore() {
            if (restoreController) restoreController.abort();
        }

        function beginRestore(session) {
            abortRestore();
            restoreController = new AbortController();
            restoreFingerprint = readFingerprint();
            const requestedFingerprint = session.fingerprint === null ? restoreFingerprint : session.fingerprint;
            return {
                signal: restoreController.signal,
                commit: id => markCalculated(id, requestedFingerprint),
                finish() {
                    restoreController = null;
                    restoreFingerprint = null;
                },
            };
        }

        function notifyChange() {
            if (status === 'current') {
                saveActiveSession(sessionId, readFingerprint());
            } else {
                clearActiveSession();
            }
            onChange(getSnapshot());
        }

        function getSnapshot() {
            return {
                status,
                sessionId,
                canSave: status === 'current',
                hasBeenSaved: Boolean(sessionId) && sessionId === savedSessionId,
            };
        }

        function statusForInputs(fingerprint) {
            const current = fingerprint === undefined ? readFingerprint() : fingerprint;
            if (current !== calculatedFingerprint) return 'stale';
            return sessionId === savedSessionId ? 'saved' : 'current';
        }

        function settle(next) {
            if (next === status) return getSnapshot();

            status = next;
            notifyChange();
            return getSnapshot();
        }

        function clear() {
            status = 'empty';
            sessionId = null;
            savedSessionId = null;
            calculatedFingerprint = null;
            notifyChange();
            return getSnapshot();
        }

        function markCalculated(id, fingerprintAtRequest) {
            if (!id) return clear();

            sessionId = id;
            calculatedFingerprint = fingerprintAtRequest === undefined ? readFingerprint() : fingerprintAtRequest;
            status = statusForInputs();
            notifyChange();
            return getSnapshot();
        }

        function markSaved() {
            if (status === 'empty') return getSnapshot();

            savedSessionId = sessionId;
            return settle(statusForInputs());
        }

        function inputsChanged(fingerprint) {
            const current = fingerprint === undefined ? readFingerprint() : fingerprint;
            if (restoreController && restoreFingerprint !== current) {
                abortRestore();
                clear();
            }
            return refresh(current);
        }

        function refresh(fingerprint) {
            if (status === 'empty') return getSnapshot();

            return settle(statusForInputs(fingerprint));
        }

        return {
            clear, getSnapshot, markSaved, refresh, inputsChanged,
            restoreCandidate, beginRestore, abortRestore,
            trackCalculation, shouldSwapCalculation, commitCalculation, invalidateCalculations,
        };
    }

    function snapshotSaveFields(scope) {
        const eventDate = scope.querySelector('input[name="event_date"]');
        const notes = scope.querySelector('textarea[name="notes"]');
        if (!eventDate && !notes) return null;

        return {
            eventDate: eventDate && eventDate.dataset.userEdited ? eventDate.value : null,
            notes: notes ? notes.value : '',
        };
    }

    function restoreSaveFields(scope, saved) {
        if (!saved) return false;

        const eventDate = scope.querySelector('input[name="event_date"]');
        const notes = scope.querySelector('textarea[name="notes"]');
        if (!eventDate && !notes) return false;

        if (saved.eventDate !== null) {
            if (eventDate) {
                eventDate.value = saved.eventDate;
                eventDate.dataset.userEdited = '1';
            }
        }
        if (saved.notes) {
            if (notes) notes.value = saved.notes;
        }
        return true;
    }

    function sanitizeVanAssignments(driverIds, assignments) {
        const sanitized = {};
        const assignedVehicles = new Set();

        for (const rawDriverId of driverIds || []) {
            const driverId = String(rawDriverId);
            const vehicleId = assignments && assignments[driverId] != null
                ? String(assignments[driverId])
                : '';
            if (!vehicleId || assignedVehicles.has(vehicleId)) continue;

            sanitized[driverId] = vehicleId;
            assignedVehicles.add(vehicleId);
        }

        return sanitized;
    }

    const SAVE_EVENT_ENDPOINT = '/api/v1/events';

    function preserveTimings(previous, html, doc) {
        if (!previous || !doc || typeof doc.createElement !== 'function') return html;
        const template = doc.createElement('template');
        template.innerHTML = html;
        const measured = new Map();
        previous.querySelectorAll('.route-card[data-timings="measured"]').forEach(card => {
            if (card.dataset.itinerary) measured.set(card.dataset.itinerary, card);
        });
        if (measured.size === 0) return html;
        let preserved = 0;
        template.content.querySelectorAll('.route-card[data-timings="stale"]').forEach(card => {
            const old = measured.get(card.dataset.itinerary);
            const oldStats = old && old.querySelector('.route-timings');
            const newStats = card.querySelector('.route-timings');
            if (!oldStats || !newStats) return;
            const oldStops = old.querySelectorAll('.stop-item');
            const newStops = card.querySelectorAll('.stop-item');
            if (oldStops.length !== newStops.length) return;
            newStats.innerHTML = oldStats.innerHTML;
            card.dataset.routeDurationSecs = old.dataset.routeDurationSecs || '';
            card.dataset.totalDistanceMeters = old.dataset.totalDistanceMeters || '';
            card.dataset.detourSecs = old.dataset.detourSecs || '';
            card.dataset.timings = 'measured';
            newStops.forEach((stop, index) => {
                stop.dataset.stopCumulativeDurationSecs = oldStops[index].dataset.stopCumulativeDurationSecs || '';
                const distance = oldStops[index].querySelector('.stop-distance');
                if (distance && !stop.querySelector('.stop-distance')) {
                    const details = stop.querySelector('.stop-details');
                    if (details) details.insertAdjacentElement('afterend', distance.cloneNode(true));
                    else stop.appendChild(distance.cloneNode(true));
                }
            });
            const attribution = old.querySelector('.route-attribution');
            const footer = card.querySelector('.route-footer');
            if (attribution && footer && !card.querySelector('.route-attribution')) {
                footer.insertAdjacentElement('afterbegin', attribution.cloneNode(true));
            }
            preserved += 1;
        });
        return preserved > 0 ? template.innerHTML : html;
    }

    function toFixedLikeGo(value) {
        const eighths = value * 8;
        const exactOddEighth = Number.isInteger(eighths) && eighths % 2 !== 0;
        if (!exactOddEighth) return value.toFixed(2);
        const scaled = value * 100;
        const floor = Math.floor(scaled);
        const roundHalfToEven = floor % 2 === 0 ? floor : floor + 1;
        return (roundHalfToEven / 100).toFixed(2);
    }

    function formatDistance(meters, useMiles) {
        return useMiles ? `${toFixedLikeGo(meters / 1609.344)} mi` : `${toFixedLikeGo(meters / 1000)} km`;
    }

    function formatDuration(seconds) {
        const mins = Math.trunc(seconds / 60);
        const secs = Math.trunc(seconds) % 60;
        if (mins === 0) return `${secs}s`;
        if (secs === 0) return `${mins}m`;
        return `${mins}m ${secs}s`;
    }

    function summarizeMeasuredCards(cards, useMiles) {
        let occupied = 0;
        let totalMeters = 0;
        let maxDetour = 0;
        let sumDetour = 0;
        for (const card of cards) {
            if (!card.hasStops) continue;
            const meters = Number(card.totalMeters);
            const detour = Number(card.detourSecs);
            if (card.timings !== 'measured' || card.totalMeters === '' || card.detourSecs === '' || !Number.isFinite(meters) || !Number.isFinite(detour)) return null;
            occupied += 1;
            totalMeters += meters;
            sumDetour += detour;
            maxDetour = Math.max(maxDetour, detour);
        }
        if (occupied === 0) return null;
        return {
            totalDistance: formatDistance(totalMeters, useMiles),
            maxDetour: formatDuration(maxDetour),
            averageDetour: formatDuration(sumDetour / occupied),
        };
    }

    function refreshRouteTotals(root) {
        const container = root && root.querySelector ? (root.matches && root.matches('.routes-container') ? root : root.querySelector('.routes-container')) : null;
        if (!container || container.dataset.outOfBalance === 'true') return false;
        const cards = [...container.querySelectorAll('.route-card')].map(card => ({
            timings: card.dataset.timings,
            hasStops: card.querySelectorAll('.stop-item').length > 0,
            totalMeters: card.dataset.totalDistanceMeters ?? '',
            detourSecs: card.dataset.detourSecs ?? '',
        }));
        const summary = summarizeMeasuredCards(cards, container.dataset.useMiles === 'true');
        if (!summary) return false;
        const fillSummaryPlaceholder = (key, value) => {
            const element = container.querySelector(`[data-summary="${key}"]`);
            if (element && element.textContent.trim() === '—') element.textContent = value;
        };
        fillSummaryPlaceholder('total-distance', summary.totalDistance);
        fillSummaryPlaceholder('max-detour', summary.maxDetour);
        fillSummaryPlaceholder('average-detour', summary.averageDetour);
        return true;
    }

    function installRouteResults({ target, html, htmx, afterRender }) {
        const expanded = target.querySelector?.('.car-toggle[aria-expanded="true"]')?.closest('.route-card')?.id;
        function restoreExpandedRoute() {
            if (!expanded || !target.ownerDocument.getElementById(expanded)) return;
            target.querySelectorAll('.car-toggle').forEach(button => {
                button.setAttribute('aria-expanded', String(button.closest('.route-card').id === expanded));
            });
        }
        if (html.includes('data-route-patch=')) {
            const template = target.ownerDocument.createElement('template');
            template.innerHTML = html;
            const patch = template.content.querySelector('[data-route-patch]');
            const container = target.querySelector('.routes-container');
            if (!patch || !container || patch.dataset.routePatch !== container.dataset.sessionId) return;
            for (const fragment of Array.from(patch.children)) {
                const previous = target.ownerDocument.getElementById(fragment.id);
                if (previous && target.contains(previous)) previous.replaceWith(fragment);
                else if (fragment.matches('.route-card')) container.querySelector('[id^="route-unused-"]').before(fragment);
                else continue;
                htmx.process(fragment);
            }
            container.dataset.routeCount = patch.dataset.routeCount;
            restoreExpandedRoute();
            refreshRouteTotals(target);
            afterRender();
            return;
        }
        const savedFields = snapshotSaveFields(target);
        target.innerHTML = preserveTimings(target, html, target.ownerDocument);
        refreshRouteTotals(target);
        htmx.process(target);
        restoreExpandedRoute();
        restoreSaveFields(target, savedFields);
        applyLocalEventDate(target);
        afterRender();
    }

    const UNCERTAIN_ROUTE_MESSAGE = 'The route update could not be confirmed. Reload the page before saving or copying routes.';

    function createRouteSessionOrchestrator({
        document, htmx, readPlanState, request, reportError, notify, afterRender,
        reportSaveBlocked, pendingChanged = () => {},
        schedule = callback => setTimeout(callback, 500),
        cancel = timeout => clearTimeout(timeout),
    }) {
        const savesInFlight = new Set();
        const uncertainSessions = new Set();
        const batchLimit = 64;
        const moveEndpoint = '/api/v1/routes/edit/move-participant';

        const queue = [];
        let timeout = null;
        let flushPromise = null;
        let inFlightSessionId = null;

        function scheduleFlush() {
            if (timeout !== null) cancel(timeout);
            timeout = schedule(flush);
        }

        function enqueue(move) {
            if (uncertainSessions.has(move.session_id)) return;
            queue.push(move);
            scheduleFlush();
            pendingChanged();
        }

        function enqueueAction(sessionId, action) {
            if (uncertainSessions.has(sessionId)) return Promise.resolve(false);
            return new Promise(resolve => {
                queue.push({ session_id: sessionId, action, resolve });
                pendingChanged();
                void flush().catch(() => {});
            });
        }

        function takeBatch() {
            const sessionId = queue[0]?.session_id;
            const moves = [];
            while (queue.length > 0 && !queue[0].action && moves.length < batchLimit && queue[0]?.session_id === sessionId) {
                moves.push(queue.shift());
            }
            return moves;
        }

        function toPayload(moves) {
            if (moves.length === 1) return moves[0];
            return {
                session_id: moves[0].session_id,
                moves: moves.map(move => ({
                    participant_id: move.participant_id,
                    from_route_index: move.from_route_index,
                    to_route_index: move.to_route_index,
                    insert_at_position: move.insert_at_position,
                })),
            };
        }

        async function run() {
            const sessionOutcomes = new Map();
            while (queue.length > 0) {
                const command = queue[0]?.action ? queue.shift() : null;
                const moves = command ? [command] : takeBatch();
                if (moves.length === 0) return { succeeded: false, sessionOutcomes };

                const sessionId = moves[0].session_id;
                inFlightSessionId = sessionId;
                let succeeded;
                try {
                    succeeded = command ? await command.action() : await dispatch(sessionId, moveEndpoint, toPayload(moves));
                } catch (error) {
                    if (!command) queue.unshift(...moves);
                    throw error;
                } finally {
                    inFlightSessionId = null;
                    command?.resolve(Boolean(succeeded));
                }
                sessionOutcomes.set(sessionId, succeeded);
                if (!succeeded) return { succeeded: false, sessionOutcomes };
            }
            return { succeeded: true, sessionOutcomes };
        }

        async function flushDetailed() {
            if (timeout !== null) {
                cancel(timeout);
                timeout = null;
            }
            if (flushPromise) return flushPromise;

            flushPromise = run();
            try {
                return await flushPromise;
            } finally {
                flushPromise = null;
                if (queue.length > 0 && timeout === null) scheduleFlush();
                pendingChanged();
            }
        }

        async function flush() {
            const result = await flushDetailed();
            return result.succeeded;
        }

        function hasPendingFor(sessionId) {
            return Boolean(sessionId) && (uncertainSessions.has(sessionId) || inFlightSessionId === sessionId || queue.some(move => move.session_id === sessionId));
        }

        function discardFor(sessionId) {
            for (let index = queue.length - 1; index >= 0; index -= 1) {
                if (queue[index]?.session_id !== sessionId) continue;
                const [entry] = queue.splice(index, 1);
                entry.resolve?.(false);
            }
            if (queue.length === 0 && timeout !== null) {
                cancel(timeout);
                timeout = null;
            }
            pendingChanged();
        }

        async function flushFor(sessionId) {
            let succeeded = true;
            while (hasPendingFor(sessionId)) {
                if (uncertainSessions.has(sessionId)) return false;
                const result = await flushDetailed();
                if (result.sessionOutcomes.get(sessionId) === false) succeeded = false;
            }
            return succeeded;
        }

        function getInstalledSessionId() {
            const container = document.querySelector('.routes-container');
            return container ? container.dataset.sessionId : null;
        }

        function renderResults(html) {
            const resultsSection = document.getElementById('results-section');
            if (!resultsSection) return;

            installRouteResults({ target: resultsSection, html, htmx, afterRender });
        }

        function applyEditResult({ requestedSessionId, ok, html, errorHeader }) {
            if (!ok) {
                reportError(html, errorHeader);
                return false;
            }
            if (getInstalledSessionId() !== requestedSessionId) return true;

            renderResults(html);
            return true;
        }

        function getSaveFormSessionId(form) {
            return form.elements.namedItem('session_id')?.value || null;
        }

        function findLiveSaveForm() {
            const sessionInput = document.querySelector('#results-section form input[name="session_id"]');
            return sessionInput ? sessionInput.closest('form') : null;
        }

        function canSubmitSaveForm(form) {
            const submitButton = form.querySelector('button[type="submit"]');
            return form.getAttribute('hx-post') === SAVE_EVENT_ENDPOINT
                && Boolean(submitButton)
                && !submitButton.disabled;
        }

        function submitSaveForm(form) {
            if (typeof form.requestSubmit === 'function') {
                form.requestSubmit();
                return;
            }

            const submitEvent = new Event('submit', { bubbles: true, cancelable: true });
            if (form.dispatchEvent(submitEvent)) form.submit();
        }

        async function submitSaveAfterEdits(requestedSessionId) {
            savesInFlight.add(requestedSessionId);
            let flushed = false;
            let liveForm = null;
            try {
                flushed = await flushFor(requestedSessionId);
            } finally {
                const candidate = getInstalledSessionId() === requestedSessionId ? findLiveSaveForm() : null;
                liveForm = candidate && getSaveFormSessionId(candidate) === requestedSessionId ? candidate : null;
                savesInFlight.delete(requestedSessionId);
            }

            if (flushed && liveForm && canSubmitSaveForm(liveForm)) {
                submitSaveForm(liveForm);
            }
        }

        function markUncertain(sessionId) {
            if (getInstalledSessionId() !== sessionId) return;
            uncertainSessions.add(sessionId);
            discardFor(sessionId);
            notify(UNCERTAIN_ROUTE_MESSAGE, 'error');
        }

        function requireSession() {
            const sessionId = getInstalledSessionId();
            if (!sessionId) notify('That route plan is no longer available. Calculate it again.', 'error');
            return sessionId;
        }

        async function dispatch(sessionId, endpoint, payload) {
            const state = readPlanState();
            if (!state.canSave || state.sessionId !== sessionId) {
                if (endpoint === moveEndpoint) discardFor(sessionId);
                return false;
            }
            try {
                const response = await request(endpoint, {
                    method: 'POST',
                    headers: {
                        'Content-Type': 'application/json',
                        'HX-Request': 'true',
                        'X-Route-Fragment': 'true',
                        'X-Route-Balance': document.querySelector('.routes-container')?.dataset.outOfBalance || '',
                    },
                    ...(payload ? { body: JSON.stringify(payload) } : {}),
                });
                if (!response.ok && ![400, 404].includes(response.status) && !endpoint.includes("/timings")) {
                    markUncertain(sessionId);
                    return false;
                }
                return applyEditResult({
                    requestedSessionId: sessionId,
                    ok: response.ok,
                    errorHeader: response.headers?.get('HX-Trigger'),
                    html: await response.text(),
                });
            } catch (error) {
                console.error('Failed to update routes:', error);
                if (!endpoint.includes('/timings')) markUncertain(sessionId);
                else notify('Could not update routes. Please try again.', 'error');
                return false;
            }
        }

        function move(participantId, fromRouteIndex, toRouteIndex, position = -1) {
            if (toRouteIndex === '' || toRouteIndex === null) return;
            const sessionId = requireSession();
            if (!sessionId) return;
            enqueue({
                session_id: sessionId,
                participant_id: parseInt(participantId),
                from_route_index: parseInt(fromRouteIndex),
                to_route_index: parseInt(toRouteIndex),
                insert_at_position: position,
            });
        }

        function swap(routeIndex1, routeIndex2) {
            const sessionId = requireSession();
            if (!sessionId) return;
            return enqueueAction(sessionId, () => dispatch(sessionId, '/api/v1/routes/edit/swap-drivers', {
                session_id: sessionId,
                route_index_1: parseInt(routeIndex1),
                route_index_2: parseInt(routeIndex2),
            }));
        }

        async function reset(confirm) {
            const sessionId = requireSession();
            if (!sessionId) return;
            if (!await confirm()) return false;
            return enqueueAction(sessionId, () => dispatch(sessionId, '/api/v1/routes/edit/reset?session_id=' + encodeURIComponent(sessionId)));
        }

        function add(driverId) {
            const sessionId = requireSession();
            if (!sessionId) return;
            return enqueueAction(sessionId, () => dispatch(sessionId, '/api/v1/routes/edit/add-driver', {
                session_id: sessionId,
                driver_id: parseInt(driverId),
            }));
        }

        function timings(routeIndex) {
            const sessionId = requireSession();
            if (!sessionId) return false;
            return enqueueAction(sessionId, () => dispatch(sessionId, '/api/v1/routes/session/timings', {
                session_id: sessionId,
                route_index: parseInt(routeIndex, 10),
            }));
        }

        async function openEditor(url) {
            const sessionId = getInstalledSessionId();
            if (!sessionId || !readPlanState().canSave) return;
            if (!await flushFor(sessionId) || sessionId !== getInstalledSessionId() || !readPlanState().canSave) return;
            try {
                await htmx.ajax('GET', url, { target: '#route-editor', swap: 'innerHTML' });
            } catch { notify('Could not open the editor. Please try again.', 'error'); }
        }

        async function submitEditor({ sessionId, action, participantId, from, destination, position }) {
            if (sessionId !== getInstalledSessionId() || !readPlanState().canSave) return false;
            if (action === 'move') {
                await move(participantId, from, destination, position);
                return flushFor(sessionId);
            }
            if (action === 'swap') return swap(from, Number(destination));
            if (action === 'add') return add(Number(destination));
            return false;
        }

        function save(form) {
            const state = readPlanState();
            if (!state.canSave) {
                reportSaveBlocked(state.status);
                return true;
            }
            const sessionId = getSaveFormSessionId(form);
            if (!sessionId || getInstalledSessionId() !== sessionId || !hasPendingFor(sessionId)) return false;
            if (!savesInFlight.has(sessionId)) void submitSaveAfterEdits(sessionId);
            return true;
        }

        function planChanged(state) {
            if (state.status !== 'current') discardFor(state.sessionId);
        }

        return {
            move, swap, reset, add, timings, openEditor, submitEditor, save, planChanged,
            clear: () => discardFor(getInstalledSessionId()),
            hasPending: () => hasPendingFor(getInstalledSessionId()),
            requiresReload: () => uncertainSessions.has(getInstalledSessionId()),
        };
    }

    const DROPOFF_ETA_SLACK_SECS = 2 * 60;

    let clockTimeFormatter;

    function formatClockTime(value) {
        if (!(value instanceof Date) || Number.isNaN(value.getTime())) {
            return '';
        }

        clockTimeFormatter ??= new Intl.DateTimeFormat(undefined, {
            hour: 'numeric',
            minute: '2-digit',
        });
        return clockTimeFormatter.format(value);
    }

    function getStopEta(baseTime, cumulativeDurationSecs, routeDurationSecs, mode, formatTime) {
        if (!(baseTime instanceof Date) || Number.isNaN(baseTime.getTime())) {
            return '';
        }
        if (cumulativeDurationSecs === null) {
            return '';
        }

        let offsetSecs = cumulativeDurationSecs;
        if (mode === 'pickup') {
            if (routeDurationSecs === null) {
                return '';
            }
            offsetSecs = cumulativeDurationSecs - routeDurationSecs;
        } else {
            offsetSecs += DROPOFF_ETA_SLACK_SECS;
        }

        return formatTime(new Date(baseTime.getTime() + (offsetSecs * 1000)));
    }

    function parseNumber(value) {
        const num = Number.parseFloat(value);
        return Number.isFinite(num) ? num : null;
    }

    function getLocationValue(location) {
        const lat = parseNumber(location?.lat);
        const lng = parseNumber(location?.lng);
        if (lat !== null && lng !== null) {
            return `${lat},${lng}`;
        }

        const address = (location?.address || '').trim();
        return address || null;
    }

    function getLocationDedupKey(location) {
        const lat = parseNumber(location?.lat);
        const lng = parseNumber(location?.lng);
        if (lat !== null && lng !== null) {
            return `${lat.toFixed(5)},${lng.toFixed(5)}`;
        }

        const address = (location?.address || '').trim();
        return address ? address.toLowerCase() : null;
    }

    function dedupeStopsByLocation(stops) {
        let previous = null;
        return stops.filter(stop => {
            const dedupKey = getLocationDedupKey(stop);
            const duplicate = dedupKey && dedupKey === previous;
            previous = dedupKey;
            return !duplicate;
        });
    }

    function formatDisplayAddress(location) {
        const address = (location?.address || '').trim();
        const addressName = (location?.addressName || '').trim();
        return addressName ? `${addressName} (${address})` : address;
    }

    function generateMapsUrls(activityLocation, driverLocation, stops, mode = 'dropoff', options = {}) {
        if (!stops || stops.length === 0) return [];

        const uniqueStops = dedupeStopsByLocation(stops);
        const locations = mode === 'pickup'
            ? [driverLocation, ...uniqueStops, activityLocation]
            : [activityLocation, ...uniqueStops, driverLocation];
        const resolvedLocations = locations.map(getLocationValue);
        if (resolvedLocations.some(location => !location) || resolvedLocations.length < 2) return [];

        const NAVIGATE_WAYPOINT_LIMIT = 3;
        const legSize = options.navigation === true ? NAVIGATE_WAYPOINT_LIMIT + 1 : resolvedLocations.length - 1;
        const urls = [];
        for (let start = 0; start < resolvedLocations.length - 1;) {
            const end = Math.min(start + legSize, resolvedLocations.length - 1);
            const waypoints = resolvedLocations.slice(start + 1, end);
            const params = new URLSearchParams({
                api: '1',
                travelmode: 'driving',
                destination: resolvedLocations[end],
            });
            if (options.navigation === true) {
                params.set('dir_action', 'navigate');
            }
            if (options.navigation !== true || start > 0) {
                params.set('origin', resolvedLocations[start]);
            }
            if (waypoints.length > 0) {
                params.set('waypoints', waypoints.join('|'));
            }
            urls.push(`https://www.google.com/maps/dir/?${params.toString()}`);
            start = end;
        }
        return urls;
    }

    function createRouteHandoff({ platform, formatTime = formatClockTime }) {
        function parseRouteTime(value) {
            if (typeof value !== 'string') return null;

            const match = value.trim().match(/^(\d{2}):(\d{2})$/);
            if (!match) return null;

            const baseTime = new Date();
            baseTime.setHours(Number.parseInt(match[1], 10), Number.parseInt(match[2], 10), 0, 0);
            return baseTime;
        }

        function readStops(routeCard, context, includeEtas = true) {
            const routeDurationSecs = parseNumber(routeCard.dataset.routeDurationSecs);
            return Array.from(routeCard.querySelectorAll('.stop-item')).map(item => ({
                element: item,
                name: item.dataset.participantName,
                address: item.dataset.participantAddress,
                addressName: item.dataset.participantAddressName,
                lat: item.dataset.participantLat,
                lng: item.dataset.participantLng,
                time: includeEtas ? getStopEta(
                    context.baseTime,
                    parseNumber(item.dataset.stopCumulativeDurationSecs),
                    routeDurationSecs,
                    context.mode,
                    formatTime,
                ) : '',
            }));
        }

        function readContainerContext(container) {
            return {
                activityLocationName: container.dataset.activityLocationName,
                activityLocation: {
                    address: container.dataset.activityLocationAddress,
                    lat: container.dataset.activityLocationLat,
                    lng: container.dataset.activityLocationLng,
                },
                baseTime: parseRouteTime(container.dataset.routeTime),
                mode: container.dataset.routeMode || 'dropoff',
            };
        }

        function readRouteCard(routeCard, context, includeEtas = true) {
            return {
                driverName: routeCard.dataset.driverName,
                driverLocation: {
                    address: routeCard.dataset.driverAddress,
                    addressName: routeCard.dataset.driverAddressName,
                    lat: routeCard.dataset.driverLat,
                    lng: routeCard.dataset.driverLng,
                },
                stops: readStops(routeCard, context, includeEtas),
            };
        }

        function formatRouteSection(context, route, audience) {
            const isParentCopy = audience === 'parent';
            let text = `Driver: ${route.driverName}\n`;
            if (!isParentCopy) {
                text += `${formatDisplayAddress(route.driverLocation)}\n`;
            }

            route.stops.forEach((stop, index) => {
                const prefix = stop.time ? `${stop.time} - ` : '';
                text += `${index + 1}. ${prefix}${stop.name}`;
                if (!isParentCopy && stop.address) {
                    text += ` - ${formatDisplayAddress(stop)}`;
                }
                text += '\n';
            });

            if (!isParentCopy) {
                const mapsUrls = generateMapsUrls(
                    context.activityLocation,
                    route.driverLocation,
                    route.stops,
                    context.mode,
                    { navigation: true },
                );
                if (mapsUrls.length <= 1) {
                    text += `\nMaps: ${mapsUrls[0] || ''}\n`;
                } else {
                    mapsUrls.forEach((url, index) => {
                        text += `\nMaps leg ${index + 1} of ${mapsUrls.length}: ${url}\n`;
                    });
                }
            }

            return text;
        }

        function formatHandoffText(context, routes, audience) {
            const when = context.baseTime ? `\n${context.mode === 'pickup' ? 'Arrive by' : 'Depart at'} ${formatTime(context.baseTime)}` : '';
            const header = `Activity Location: ${context.activityLocationName}\n${context.activityLocation.address || ''}${when}\n\n`;
            return header + routes
                .map(route => formatRouteSection(context, route, audience))
                .join('\n');
        }

        async function copyToClipboard(text) {
            try {
                await platform.copyText(text);
                return true;
            } catch {
                platform.notify('Could not copy. Try again.', 'error');
                return false;
            }
        }

        function routeText(routeCard, audience) {
            const context = readContainerContext(routeCard.closest('.routes-container'));
            return formatHandoffText(context, [readRouteCard(routeCard, context)], audience);
        }

        async function copyRoute(routeCard, audience = 'driver') {
            if (!routeCard?.closest('.routes-container')) return false;
            return copyToClipboard(routeText(routeCard, audience));
        }

        async function copyAllRoutes(container) {
            if (!container) return false;

            const routeCards = Array.from(container.querySelectorAll('.route-card'));
            if (routeCards.length === 0) return false;

            const context = readContainerContext(container);
            const routes = routeCards.map(routeCard => readRouteCard(routeCard, context));
            return copyToClipboard(formatHandoffText(context, routes, 'driver'));
        }

        async function previewRoute(routeCard) {
            if (!routeCard) return false;

            const container = routeCard.closest('.routes-container');
            if (!container) return false;

            const context = readContainerContext(container);
            const route = readRouteCard(routeCard, context, false);
            const [mapsUrl] = generateMapsUrls(
                context.activityLocation,
                route.driverLocation,
                route.stops,
                context.mode,
            );
            if (!mapsUrl) {
                platform.notify('This route cannot be opened in Google Maps.', 'warning');
                return false;
            }

            try {
                await platform.openUrl(mapsUrl);
                return true;
            } catch {
                platform.notify('Could not open Google Maps. Check whether your browser blocked the new tab.', 'error');
                return false;
            }
        }

        function populateEtas(container) {
            if (!container) return;

            const context = readContainerContext(container);
            if (!context.baseTime) {
                container.querySelectorAll('.stop-eta').forEach(element => {
                    element.textContent = '';
                });
                return;
            }

            const clock = container.querySelector?.('.ride-hero time');
            if (clock) clock.textContent = formatTime(context.baseTime);
            container.querySelectorAll('.route-card').forEach(routeCard => {
                const endpoint = routeCard.querySelector?.('.end-eta');
                const duration = parseNumber(routeCard.dataset.routeDurationSecs);
                if (endpoint) endpoint.textContent = getStopEta(context.baseTime, duration, duration, context.mode, formatTime);
                readStops(routeCard, context).forEach(stop => {
                    const etaElement = stop.element.querySelector('.stop-eta');
                    if (etaElement) etaElement.textContent = stop.time || '';
                });
            });
        }

        return { copyAllRoutes, copyRoute, populateEtas, previewRoute, routeText };
    }

    function bootBrowser() {
        function toastMessage(errorHeader) {
            if (!errorHeader) return undefined;
            try {
                return JSON.parse(errorHeader).showToast?.message;
            } catch (_) {
                return undefined;
            }
        }
        function errorBodyMessage(response) {
            try {
                const json = JSON.parse(response);
                return json.error?.message || json.message || '';
            } catch (_) {
                return /<[^>]+>/.test(response) ? undefined : null;
            }
        }
        function extractErrorMessage(response, errorHeader) {
            const toasted = toastMessage(errorHeader);
            if (typeof toasted === 'string') response = toasted;
            const fallback = 'An error occurred. Please try again.';
            if (typeof response !== 'string') return fallback;
            let message = response;
            const alert = response.match(/<div[^>]*class="alert[^"]*"[^>]*>([^<]+)</);
            if (alert) message = alert[1];
            else {
                const parsed = errorBodyMessage(response);
                if (parsed === undefined) return fallback;
                if (parsed !== null) message = parsed;
            }
            if (typeof message !== 'string') return fallback;
            message = message.trim();
            return message.length <= 240 && /[a-z]{2}/i.test(message) ? message : fallback;
        }

        function getToastContainer() {
            let container = document.getElementById('toast-container');
            if (!container) {
                container = document.createElement('div');
                container.id = 'toast-container';
                container.className = 'toast-container';
                container.setAttribute('role', 'status');
                container.setAttribute('aria-live', 'polite');
                container.setAttribute('aria-atomic', 'true');
                document.body.appendChild(container);
            }
            return container;
        }

        // Lift toasts above whichever sticky planner bar is pinned to the bottom of the viewport.
        function pinnedBarOffset(container) {
            const area = container.getBoundingClientRect?.();
            const bars = document.querySelectorAll?.('.planner-page .handoff-actions') || [];
            const tops = Array.from(bars, bar => bar.getBoundingClientRect?.())
                .filter(rect => rect?.height && rect.top < window.innerHeight && rect.bottom >= window.innerHeight - 2)
                .filter(rect => !area?.width || (rect.right > area.left && rect.left < area.right))
                .map(rect => window.innerHeight - rect.top);
            return tops.length ? `${Math.round(Math.max(...tops) + 12)}px` : '';
        }

        function showToast(message, type = 'error', duration = 5000) {
            const container = getToastContainer();

            const toast = document.createElement('div');
            toast.className = 'toast' + (type === 'warning' ? ' toast-warning' : type === 'success' ? ' toast-success' : '');

            const iconSvg = type === 'success'
                ? '<svg class="toast-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><path d="M20 6L9 17l-5-5"/></svg>'
                : '<svg class="toast-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2"><circle cx="12" cy="12" r="10"/><line x1="12" y1="8" x2="12" y2="12"/><line x1="12" y1="16" x2="12.01" y2="16"/></svg>';

            toast.innerHTML = iconSvg;

            const messageSpan = document.createElement('span');
            messageSpan.className = 'toast-message';
            messageSpan.textContent = message;
            toast.appendChild(messageSpan);

            const closeButton = document.createElement('button');
            closeButton.type = 'button';
            closeButton.setAttribute('aria-label', 'Dismiss');
            closeButton.className = 'toast-close';
            closeButton.innerHTML = '&times;';
            toast.appendChild(closeButton);

            closeButton.addEventListener('click', () => dismissToast(toast));

            if (container.style) container.style.bottom = pinnedBarOffset(container);
            container.appendChild(toast);

            if (duration > 0) {
                setTimeout(() => dismissToast(toast), duration);
            }

            return toast;
        }

        function dismissToast(toast) {
            if (!toast || toast.classList.contains('toast-out')) return;
            toast.classList.add('toast-out');
            setTimeout(() => toast.remove(), 200);
        }

        getToastContainer();
        document.addEventListener('keydown', event => {
            if (event.key === 'Escape' && !event.defaultPrevented && !document.querySelector('.confirm-overlay.is-open, .ui-select.is-open')) {
                document.querySelectorAll('#toast-container .toast').forEach(dismissToast);
            }
        });
        document.body.addEventListener('htmx:beforeRequest', event => {
            if (['calculate-btn', 'recalc-form'].includes(event.detail?.elt?.id)) {
                document.querySelectorAll('#toast-container .toast').forEach(dismissToast);
            }
        });
        document.body.addEventListener('htmx:afterSettle', () => {
            const container = document.getElementById('toast-container');
            if (container?.children.length && container.style) container.style.bottom = pinnedBarOffset(container);
        });
        for (const name of ['htmx:sendError', 'htmx:timeout', 'htmx:responseError']) {
            document.body.addEventListener(name, event => {
                if (event.detail?.elt?.id === 'calculate-btn') setCalculateButtonLoading(false);
                const xhr = event.detail?.xhr;
                if (name === 'htmx:responseError' && (xhr?.getResponseHeader?.('HX-Trigger') || xhr?.getResponseHeader?.('X-RHR-Access-Panel'))) return;
                const message = name !== 'htmx:responseError'
                    ? 'Could not reach the server. Check your connection and try again.'
                    : ({413: 'That file is too large. Choose a smaller file and try again.',
                        403: 'You no longer have access. Sign in again.',
                        503: 'The service is temporarily unavailable. Try again in a minute.'}[xhr?.status]
                        || 'An error occurred. Please try again.');
                const detailsFailed = name === 'htmx:responseError' && event.detail?.elt?.id?.startsWith('event-detail-');
                showToast(detailsFailed ? "Could not load this event's details. Try again." : message, 'error');
            });
        }

        document.addEventListener('showToast', function(evt) {
            const detail = evt.detail;
            if (detail && detail.message) {
                showToast(detail.message, detail.type || 'success', detail.duration || 5000);
            }
        });

        function showRouteError(response, errorHeader) {
            const message = extractErrorMessage(response, errorHeader);
            showToast(message, 'error');
        }

        const routeHandoff = createRouteHandoff({
            platform: {
                copyText: async text => {
                    try {
                        await navigator.clipboard.writeText(text);
                    } catch (error) {
                        console.error('Failed to copy to clipboard:', error);
                        throw error;
                    }
                },
                openUrl: async url => {
                    // Open synchronously; noopener returns null even on success.
                    window.open(url, '_blank', 'noopener,noreferrer');
                },
                notify: showToast,
            },
        });

        function refreshEtas() {
            routeHandoff.populateEtas(document.querySelector('.routes-container'));
        }

        function refreshResultsView() {
            refreshEtas();
            syncUndo();
            applyPlanStateAffordance(plannerState.getSnapshot().status);
        }

        function getSessionId() {
            const container = document.querySelector('.routes-container');
            return container ? container.dataset.sessionId : null;
        }

        const routeSessionOrchestrator = createRouteSessionOrchestrator({
            document,
            htmx,
            readPlanState: () => plannerState.refresh(),
            request: (url, options) => (window.authFetch || fetch)(url, options),
            pendingChanged: () => applyPlanStateAffordance(plannerState.getSnapshot().status),
            reportError: showRouteError,
            notify: showToast,
            reportSaveBlocked: status => showToast(PLAN_STATE_MESSAGES[status] || PLAN_STATE_MESSAGES.stale, 'warning'),
            afterRender: refreshResultsView,
        });

        async function moveParticipant(participantId, fromRouteIndex, toRouteIndex) {
            return routeSessionOrchestrator.move(participantId, fromRouteIndex, toRouteIndex);
        }

        function isSaveEventForm(form) {
            return form instanceof HTMLFormElement && form.getAttribute('hx-post') === SAVE_EVENT_ENDPOINT;
        }

        document.addEventListener('submit', function(evt) {
            const form = evt.target;
            if (!isSaveEventForm(form)) return;

            if (!routeSessionOrchestrator.save(form)) return;
            evt.preventDefault();
            evt.stopImmediatePropagation();
        }, true);

        async function openRouteEditor(button) {
            return routeSessionOrchestrator.openEditor(button.dataset.editorUrl);
        }

        async function submitRouteEditor(event) {
            event.preventDefault();
            const form = event.target;
            const values = new FormData(form);
            const sessionId = values.get('session_id');
            if (sessionId !== getSessionId() || !plannerState.refresh().canSave || !form.reportValidity()) return;
            const destination = values.get('destination');
            if (destination === null || destination === '') return;
            const button = form.querySelector('button[type="submit"]');
            if (button.disabled) return;
            button.disabled = true;
            const action = values.get('action');
            const from = Number(values.get('from_route_index'));
            const participantId = values.get('participant_id');
            const original = action === 'move' ? Array.from(document.querySelectorAll(
                `.route-card[data-route-index="${from}"] .stop-item`), stop => stop.dataset.participantId) : [];
            try {
                const changed = await routeSessionOrchestrator.submitEditor({sessionId, action, participantId, from, destination});
                if (!changed || sessionId !== getSessionId()) return;
                lastEdit = null;
                if (action === 'move' || action === 'swap') {
                    // A household can include stops before the rider the user clicked.
                    const remaining = new Set(Array.from(document.querySelectorAll(
                        `.route-card[data-route-index="${from}"] .stop-item`), stop => stop.dataset.participantId));
                    const position = original.findIndex(id => !remaining.has(id));
                    lastEdit = {sessionId, action, participantId, from: Number(destination), destination: String(from), position};
                }
                if (form.isConnected) root.closeRouteEditor();
                syncUndo();
                document.querySelector(`.route-card[data-route-index="${from}"] .car-heading button`)?.focus({preventScroll: true});
            } finally { if (button.isConnected) button.disabled = false; }
        }

        let lastEdit = null;
        function syncUndo() {
            const undo = document.getElementById('undo-route');
            if (undo) undo.hidden = !lastEdit || lastEdit.sessionId !== getSessionId();
        }

        async function undoRoute() {
            const edit = lastEdit;
            if (!edit || edit.sessionId !== getSessionId() || routeSessionOrchestrator.hasPending()) return;
            lastEdit = null;
            syncUndo();
            if (!await routeSessionOrchestrator.submitEditor(edit)) lastEdit = edit;
            syncUndo();
            document.querySelector('.routes-container .ride-back')?.focus({preventScroll: true});
        }

        async function swapDrivers(routeIndex1) {
            const selectElement = document.getElementById('swap-select-' + routeIndex1);
            const routeIndex2 = selectElement ? selectElement.value : null;
            if (!routeIndex2) {
                showToast('Please select a driver to swap with.', 'warning');
                return;
            }
            return routeSessionOrchestrator.swap(routeIndex1, routeIndex2);
        }

        async function resetRoutes() {
            const reset = await routeSessionOrchestrator.reset(() => root.showConfirmDialog('Reset changes? Your edits will be lost.'));
            if (reset) lastEdit = null;
            syncUndo();
            return reset;
        }

        async function showRouteTimings(button) {
            const card = button && button.closest ? button.closest('.route-card') : null;
            if (!getSessionId() || !card) {
                showToast('That route plan is no longer available. Calculate it again.', 'error');
                return false;
            }
            button.disabled = true;
            try {
                const rendered = await routeSessionOrchestrator.timings(card.dataset.routeIndex);
                if (!rendered && button.isConnected) button.disabled = false;
                return rendered;
            } catch (error) {
                if (button.isConnected) button.disabled = false;
                throw error;
            }
        }

        async function addUnusedDriver(driverId) {
            return routeSessionOrchestrator.add(driverId);
        }

        function showCopied(button, message) {
            if (!button || button.classList.contains('btn-success')) return;
            button.classList.add('btn-success');
            showToast(message, 'success', 1800);
            setTimeout(() => {
                button.classList.remove('btn-success');
            }, 2000);
        }

        async function copyRoute(button, audience) {
            if (routeSessionOrchestrator.hasPending()) return false;
            const copied = await routeHandoff.copyRoute(button?.closest('.route-card'), audience);
            if (copied) showCopied(button, audience === 'parent' ? 'Copied for parents' : 'Copied for driver');
            return copied;
        }

        async function copyAllRoutes() {
            if (routeSessionOrchestrator.hasPending()) return false;
            const copied = await routeHandoff.copyAllRoutes(document.querySelector('.routes-container'));
            if (copied) showCopied(document.getElementById('copy-all-btn'), 'All routes copied');
            return copied;
        }

        function previewRoute(button) {
            if (routeSessionOrchestrator.hasPending()) return false;
            const card = button.closest('.route-card');
            const dialog = document.getElementById('message-preview');
            if (!dialog) return routeHandoff.previewRoute(card);
            const options = dialog.querySelectorAll('[data-audience]');
            const copy = dialog.querySelector('[data-copy-message]');
            const select = audience => {
                for (const option of options) option.setAttribute('aria-pressed', String(option.dataset.audience === audience));
                dialog.querySelector('pre').textContent = routeHandoff.routeText(card, audience);
                copy.disabled = card.querySelector('[data-session-action="copy"]').disabled;
                copy.onclick = async () => {
                    if (!card.isConnected || routeSessionOrchestrator.hasPending()) return;
                    if (await routeHandoff.copyRoute(card, audience)) {
                        dialog.close();
                        showToast(audience === 'parent' ? 'Parent message copied.' : 'Driver message copied.', 'success');
                    }
                };
            };
            for (const option of options) option.onclick = () => select(option.dataset.audience);
            dialog.querySelector('[data-open-map]').onclick = () => routeHandoff.previewRoute(card);
            select('driver');
            dialog.showModal();
        }

        refreshEtas();

        document.addEventListener('htmx:afterSwap', function(event) {
            if (event.detail && event.detail.target && event.detail.target.id === 'results-section') {
                refreshEtas();
            }
        });

        const EVENT_PLANNER_DRAFT_KEY = 'ride-home-router:event-planner-draft:v1';
        const EVENT_PLANNER_MODES = new Set(['dropoff', 'pickup']);
        let deferPlannerSync = false;
        let plannerRestoreFailed = false;
        let swappedSaveFields = null;

        const PLAN_STATE_MESSAGES = {
            stale: 'Plan changed — recalculate routes before copying or saving them.',
            saved: 'Event saved. Recalculate to plan another event.',
        };
        const SESSION_ACTION_CONTROLS = '[data-session-action]';
        const PLAN_STATE_LOCKS = {
            stale: '[data-session-action="copy"], [data-session-action="edit"], [data-session-action="feedback"], [data-session-action="save"]',
            saved: '[data-session-action="edit"], [data-session-action="feedback"], [data-session-action="save"]',
        };

        function setPlanStateBanner(container, message) {
            const banner = container.querySelector('.planner-plan-state-banner');
            if (!banner) return;

            banner.textContent = message || '';
            banner.hidden = !message;
        }

        function setSessionActionsLocked(container, lockSelector, reason) {
            container.querySelectorAll(SESSION_ACTION_CONTROLS).forEach(control => {
                if (lockSelector && control.matches(lockSelector)) {
                    if (control.disabled && !control.dataset.planLocked) return;
                    control.disabled = true;
                    control.dataset.planLocked = '1';
                    control.setAttribute('title', reason);
                    return;
                }
                if (!control.dataset.planLocked) return;
                control.disabled = false;
                control.removeAttribute('title');
                delete control.dataset.planLocked;
            });
        }

        function applyPlanStateAffordance(status) {
            const resultsSection = document.getElementById('results-section');
            const container = resultsSection ? resultsSection.querySelector('.routes-container') : null;
            if (!container) return;

            const pendingEdits = routeSessionOrchestrator.hasPending();
            const editPlanButton = container.querySelector('.ride-back');
            if (editPlanButton) editPlanButton.disabled = pendingEdits;
            const message = routeSessionOrchestrator.requiresReload() ? UNCERTAIN_ROUTE_MESSAGE
                : pendingEdits ? 'Updating routes. Copy, preview and save will be available in a moment.' : PLAN_STATE_MESSAGES[status] || '';
            let lockedActions = PLAN_STATE_LOCKS[status] || '';
            if (pendingEdits) {
                lockedActions = [lockedActions, '[data-session-action="copy"], [data-session-action="preview"], [data-session-action="save"]'].filter(Boolean).join(', ');
            }
            if (routeSessionOrchestrator.requiresReload()) {
                lockedActions = '[data-session-action]';
            }
            setPlanStateBanner(container, message);
            setSessionActionsLocked(container, lockedActions, message);
        }

        const planSelection = createPlanSelection();
        const workspace = document.getElementById('planner-workspace');
        const back = document.getElementById('back-to-routes');
        let editingPlan = null;

        function editPlan() {
            if (routeSessionOrchestrator.hasPending()) return;
            editingPlan = {...readPlannerInputs(), labelFilters: planSelection.readFilters()};
            workspace.classList.add('editing');
            back.hidden = false;
            refreshTicket();
            workspace.scrollTop = 0;
            workspace.querySelector('#event-form h1').focus({preventScroll: true});
            window.scrollTo(0, 0);
        }

        function showRoutes() {
            editingPlan = null;
            back.hidden = true;
            workspace.classList.remove('editing');
            workspace.scrollTop = 0;
            const heading = workspace.querySelector('.routes-container h1');
            if (heading) {
                workspace.querySelector('.results-scroll').scrollTop = 0;
                heading.focus({preventScroll: true});
                window.scrollTo(0, 0);
            } else {
                document.getElementById('results-section').scrollIntoView({block: 'start'});
            }
        }

        if (back) back.onclick = async () => {
            if (!editingPlan || deferPlannerSync) return;
            if (readPlannerFingerprint() !== fingerprintInputs(editingPlan)) {
                try {
                    await restoreEventPlannerDraft(editingPlan);
                    saveEventPlannerDraft();
                } catch {
                    showToast('Could not restore your plan. Try again or clear the selection.', 'error');
                    return;
                }
            }
            showRoutes();
        };

        function refreshTicket() {
            if (!workspace) return;
            const location = document.getElementById('activity-location-native');
            document.getElementById('ticket-location').textContent = location?.selectedOptions[0]?.text || 'Choose location';
            const pickup = workspace.querySelector('[name=mode]:checked')?.value === 'pickup';
            document.getElementById('time-caption').textContent = pickup ? 'Arrive by' : 'Depart at';
            const time = document.getElementById('route-time').value;
            const clock = time ? formatClockTime(new Date('2000-01-01T' + time)) : '';
            document.getElementById('ticket-mode').textContent = [pickup ? 'Pickup' : 'Dropoff', clock].filter(Boolean).join(' · ');
            if (editingPlan) back.querySelector('span').textContent =
                readPlannerFingerprint() === fingerprintInputs(editingPlan) ? 'Back to routes' : 'Discard changes';
        }

        function toggleRoute(button) {
            const opening = button.getAttribute('aria-expanded') !== 'true';
            for (const toggle of workspace.querySelectorAll('.car-toggle')) {
                toggle.setAttribute('aria-expanded', String(toggle === button && opening));
            }
            if (opening) button.closest('.route-card').scrollIntoView({block: 'start'});
        }

        if (workspace) document.getElementById('route-time').addEventListener('input', refreshTicket);

        function readPlannerInputs() {
            const form = getEventForm();
            if (!form) return null;

            const activityLocation = form.querySelector('select[name="activity_location_id"]');
            const selectedMode = form.querySelector('input[name="mode"]:checked');
            const routeTime = form.querySelector('input[name="route_time"]');

            const selection = planSelection.read();
            return {
                activityLocationId: activityLocation ? activityLocation.value : '',
                participantIds: selection.participantIds,
                driverIds: selection.driverIds,
                mode: selectedMode ? selectedMode.value : 'dropoff',
                routeTime: routeTime ? routeTime.value : '',
                vanAssignments: selection.vanAssignments,
            };
        }

        function fingerprintInputs(inputs) {
            return JSON.stringify({
                activityLocationId: inputs.activityLocationId,
                participantIds: [...inputs.participantIds].sort(),
                driverIds: [...inputs.driverIds].sort(),
                mode: inputs.mode,
                routeTime: inputs.routeTime,
                vanAssignments: Object.keys(inputs.vanAssignments).sort()
                    .map(key => [key, inputs.vanAssignments[key]]),
            });
        }

        function readPlannerFingerprint(preRead) {
            const inputs = preRead === undefined ? readPlannerInputs() : preRead;
            return inputs ? fingerprintInputs(inputs) : '';
        }

        const plannerState = createPlannerState({
            readFingerprint: readPlannerFingerprint,
            storage: {
                getItem: key => window.localStorage.getItem(key),
                setItem: (key, value) => window.localStorage.setItem(key, value),
                removeItem: key => window.localStorage.removeItem(key),
            },
            onChange: function(state) {
                routeSessionOrchestrator.planChanged(state);
                applyPlanStateAffordance(state.status);
            },
        });

        function getEventForm() {
            return document.getElementById('event-form');
        }

        function getEventPlannerDraft() {
            try {
                const raw = window.localStorage.getItem(EVENT_PLANNER_DRAFT_KEY);
                if (!raw) return null;

                const parsed = JSON.parse(raw);
                if (!parsed || typeof parsed !== 'object') return null;

                const assignments = parsed.vanAssignments && typeof parsed.vanAssignments === 'object'
                    ? parsed.vanAssignments
                    : {};
                const sanitized = sanitizeVanAssignments(parsed.driverIds, assignments);
                const assignmentKeys = Object.keys(assignments);
                const sanitizedKeys = Object.keys(sanitized);
                const assignmentsChanged = assignmentKeys.length !== sanitizedKeys.length
                    || sanitizedKeys.some(key => String(assignments[key]) !== sanitized[key]);
                if (assignmentsChanged) {
                    parsed.vanAssignments = sanitized;
                    window.localStorage.setItem(EVENT_PLANNER_DRAFT_KEY, JSON.stringify(parsed));
                }
                return parsed;
            } catch (err) {
                console.warn('Failed to read event planner draft', err);
                return null;
            }
        }

        function writeEventPlannerDraft(inputs) {
            if (!inputs) return;

            const draft = Object.assign({}, inputs, { labelFilters: planSelection.readFilters() });

            try {
                window.localStorage.setItem(EVENT_PLANNER_DRAFT_KEY, JSON.stringify(draft));
            } catch (err) {
                console.warn('Failed to save event planner draft', err);
            }
        }

        function saveEventPlannerDraft() {
            if (deferPlannerSync || plannerRestoreFailed) return;

            const inputs = readPlannerInputs();
            const fingerprint = readPlannerFingerprint(inputs);
            writeEventPlannerDraft(inputs);
            plannerState.inputsChanged(fingerprint);
            refreshTicket();
        }

        function clearEventPlannerDraft() {
            try {
                window.localStorage.removeItem(EVENT_PLANNER_DRAFT_KEY);
            } catch (err) {
                console.warn('Failed to clear event planner draft', err);
            }
        }

        async function restorePlannerLocation(id) {
            const response = await (window.authFetch || fetch)('/api/v1/planner/location-editor', {method: 'POST', headers: {'HX-Request': 'true', 'Content-Type': 'application/x-www-form-urlencoded'}, body: new URLSearchParams({location_id: id}), signal: AbortSignal.timeout(15000)});
            if (!response.ok) return false;
            const template = document.createElement('template');
            template.innerHTML = await response.text();
            const replacement = template.content.querySelector('#event-activity-location-select');
            const previous = document.getElementById('event-activity-location-select');
            if (!replacement || !previous) return false;
            previous.replaceWith(replacement);
            htmx.process(replacement);
            return true;
        }

        async function restoreEventPlannerDraft(draft = getEventPlannerDraft()) {
            const form = getEventForm();
            if (!draft || !form) return;

            deferPlannerSync = true;
            form.inert = true;
            const calculate = document.getElementById('calculate-btn');
            if (calculate) calculate.disabled = true;
            let restored = false;
            try {
                const restoreFields = (async () => {
                    let activityLocation = form.querySelector('select[name="activity_location_id"]');
                    if (activityLocation && typeof draft.activityLocationId === 'string') {
                        if (activityLocation.dataset?.onDemand && draft.activityLocationId) {
                            if (!await restorePlannerLocation(draft.activityLocationId)) throw new Error('Location restoration failed');
                            activityLocation = form.querySelector('select[name="activity_location_id"]');
                        }
                        activityLocation.value = draft.activityLocationId;
                    }

                    const mode = typeof draft.mode === 'string' && EVENT_PLANNER_MODES.has(draft.mode)
                        ? draft.mode
                        : null;
                    if (mode) {
                        const modeInput = form.querySelector(`input[name="mode"][value="${mode}"]`);
                        if (modeInput) modeInput.checked = true;
                    }

                    const routeTime = form.querySelector('input[name="route_time"]');
                    if (routeTime && typeof draft.routeTime === 'string') {
                        routeTime.value = draft.routeTime;
                    }
                })();

                await planSelection.restore(draft, restoreFields);
                restored = true;
            } finally {
                plannerRestoreFailed = !restored;
                form.inert = false;
                if (calculate) calculate.disabled = !restored;
                updateRouteTimeCopy();
                ensureDefaultRouteTime();
                deferPlannerSync = false;
            }
        }

        function updateRouteTimeCopy() {
            const form = getEventForm();
            if (!form) return;

            const selectedMode = form.querySelector('input[name="mode"]:checked');
            const mode = selectedMode ? selectedMode.value : 'dropoff';
            const label = document.getElementById('route-time-label');
            const help = document.getElementById('route-time-help');
            const input = form.querySelector('input[name="route_time"]');

            if (mode === 'pickup') {
                if (label) label.textContent = 'Arrive at activity location by';
                if (help) help.textContent = 'Pickup routes end at the activity location. Stop times in the copied lists count back from this time.';
                if (input) input.setAttribute('aria-label', 'Arrive at activity location by');
                return;
            }

            if (label) label.textContent = 'Depart activity location at';
            if (help) help.textContent = 'Dropoff routes start at the activity location. Stop times in the copied lists count forward from this time.';
            if (input) input.setAttribute('aria-label', 'Depart activity location at');
        }

        function getDefaultRouteTimeValue() {
            const now = new Date();
            const rounded = Math.ceil(now.getMinutes() / 15) * 15;
            now.setSeconds(0, 0);
            if (rounded === 60) {
                now.setHours(now.getHours() + 1, 0, 0, 0);
            } else {
                now.setMinutes(rounded, 0, 0);
            }

            const hours = String(now.getHours()).padStart(2, '0');
            const minutes = String(now.getMinutes()).padStart(2, '0');
            return `${hours}:${minutes}`;
        }

        function ensureDefaultRouteTime() {
            const form = getEventForm();
            if (!form) return;

            const input = form.querySelector('input[name="route_time"]');
            if (!input || input.value) return;

            input.value = getDefaultRouteTimeValue();
        }

        function createPlanSelection() {
            function getCheckedInputs(selector) {
                return Array.from(document.querySelectorAll(selector)).filter(input => input.checked);
            }

            function getVanAssignments() {
                const assignments = {};
                document.querySelectorAll('.van-assignment-select').forEach(select => {
                    if (!select.disabled && select.value) {
                        assignments[select.dataset.driverId] = select.value;
                    }
                });
                return assignments;
            }

            function updateVanSelectionOptions() {
                const selects = document.querySelectorAll('.van-assignment-select');
                const driverIds = Array.from(selects)
                    .filter(select => !select.disabled)
                    .map(select => select.dataset.driverId);
                const sanitized = sanitizeVanAssignments(driverIds, getVanAssignments());
                const assignedVehicles = new Map();

                selects.forEach(select => {
                    if (!select.disabled) {
                        select.value = sanitized[select.dataset.driverId] || '';
                        if (select.value) {
                            assignedVehicles.set(select.value, select.dataset.driverId);
                        }
                    }
                });

                selects.forEach(select => {
                    Array.from(select.options).forEach(option => {
                        if (!option.value) {
                            option.disabled = false;
                            return;
                        }

                        const owner = assignedVehicles.get(option.value);
                        option.disabled = !!owner && owner !== select.dataset.driverId;
                    });
                });
            }

            function handleVanAssignmentChange() {
                updateVanSelectionOptions();
                updateEventStats();
                saveEventPlannerDraft();
            }

            function renderVanAssignmentsPanel() {
                document.querySelectorAll('.driver-checkbox').forEach(checkbox => {
                    const row = checkbox.closest('.select-row');
                    const inline = row?.querySelector('.van-assignment-inline');
                    const select = row?.querySelector('.van-assignment-select') || document.getElementById(`van-assignment-${checkbox.value}`);
                    if (!select) return;
                    row?.classList.toggle('has-van-assignment', checkbox.checked);
                    inline?.classList.toggle('hidden', !checkbox.checked);
                    select.disabled = !checkbox.checked;
                    if (!checkbox.checked && select.value) {
                        const option = new Option('Personal vehicle', '', true, true);
                        option.dataset.capacity = checkbox.dataset.capacity;
                        select.replaceChildren(option);
                        const label = inline?.querySelector('.van-assignment-current');
                        if (label) label.textContent = `Personal vehicle · ${checkbox.dataset.capacity} seats`;
                    }
                });
                handleVanAssignmentChange();
            }

            function updateEventStats() {
                const participants = getCheckedInputs('.participant-checkbox');
                const drivers = getCheckedInputs('.driver-checkbox');

                let totalCapacity = 0;
                drivers.forEach(cb => {
                    const select = document.getElementById(`van-assignment-${cb.value}`);
                    if (select) {
                        totalCapacity += parseInt(select.options[select.selectedIndex]?.dataset.capacity ?? cb.dataset.capacity, 10) || 0;
                        return;
                    }
                    totalCapacity += parseInt(cb.dataset.capacity, 10) || 0;
                });

                const participantsCount = participants.length;
                const driversCount = drivers.length;

                const participantsCountEl = document.getElementById('participants-selected-count');
                if (participantsCountEl) participantsCountEl.textContent = participantsCount;

                const driversCountEl = document.getElementById('drivers-selected-count');
                if (driversCountEl) driversCountEl.textContent = driversCount;

                const seatsEl = document.getElementById('drivers-selected-seats');
                if (seatsEl) seatsEl.textContent = totalCapacity;

                for (const [kind, count] of Object.entries({participants: participantsCount, drivers: driversCount, seats: totalCapacity})) {
                    document.querySelectorAll(`[data-picker-summary="${kind}"]`).forEach(el => { el.textContent = count; });
                }

                const statsEl = document.getElementById('selection-stats');
                if (statsEl) {
                    const parts = [];
                    parts.push(`${participantsCount} participant${participantsCount === 1 ? '' : 's'}`);
                    parts.push(`${driversCount} driver${driversCount === 1 ? '' : 's'}`);
                    parts.push(`${totalCapacity} seat${totalCapacity === 1 ? '' : 's'}`);
                    statsEl.textContent = parts.join(' • ');

                    statsEl.classList.add('text-muted');
                }

                const meter = document.getElementById('seat-meter');
                if (meter) {
                    const shortage = participantsCount - totalCapacity;
                    meter.dataset.state = shortage > 0 ? 'short' : 'ok';
                    const fill = document.getElementById('seat-meter-fill');
                    fill.style.width = `${totalCapacity ? Math.min(100, 100 * participantsCount / totalCapacity) : 0}%`;
                    const divisions = Math.min(30, Math.max(1, totalCapacity));
                    meter.querySelector('.seat-meter-track').style.maskImage =
                        `repeating-linear-gradient(90deg, #000 0 calc(${100 / divisions}% - 4px), transparent 0 ${100 / divisions}%)`;
                    document.getElementById('seat-unit').textContent = totalCapacity === 1 ? 'Seat' : 'Seats';
                    document.getElementById('driver-unit').textContent = driversCount === 1 ? 'driver' : 'drivers';
                    document.getElementById('seat-meter-text').textContent = shortage > 0
                        ? `Need ${shortage} more seat${shortage === 1 ? '' : 's'}`
                        : !driversCount ? 'Choose drivers to add seats' : !shortage ? 'All seats filled'
                            : `${-shortage} spare seat${shortage === -1 ? '' : 's'}`;
                    refreshTicket();
                }
            }

            function getActiveLabelFilters(listId) {
                return Array.from(document.querySelectorAll(`.label-filter-chip[data-list-id="${listId}"].is-active`))
                    .map(button => button.dataset.labelId);
            }

            function getPlannerLabelFilters() {
                return {
                    participants: getActiveLabelFilters('participants-selection'),
                    drivers: getActiveLabelFilters('drivers-selection'),
                };
            }

            function applyPlannerLabelFilters(filters) {
                const participantFilters = Array.isArray(filters && filters.participants) ? filters.participants.map(String) : [];
                const driverFilters = Array.isArray(filters && filters.drivers) ? filters.drivers.map(String) : [];

                setActiveLabelFilters('participants-selection', participantFilters);
                setActiveLabelFilters('drivers-selection', driverFilters);
            }

            function setActiveLabelFilters(listId, activeIDs) {
                const active = new Set(activeIDs || []);
                document.querySelectorAll(`.label-filter-chip[data-list-id="${listId}"]`).forEach(button => {
                    const isActive = active.has(String(button.dataset.labelId));
                    button.classList.toggle('is-active', isActive);
                    button.setAttribute('aria-pressed', isActive ? 'true' : 'false');
                });
            }

            const pickerRequests = new Map();
            const pickerSearchTimers = new Map();

            async function requestPlannerPicker(kind, offset = 0, selectAll = false, restoreInputs = null, applyAfter = null) {
                if (!['participants', 'drivers'].includes(kind)) return false;
                const current = document.getElementById(`${kind}-picker`);
                if (!current) return false;
                const name = kind === 'drivers' ? 'driver_ids' : 'participant_ids';
                const key = kind === 'drivers' ? 'driverIds' : 'participantIds';
                const inputs = restoreInputs || readPlannerInputs();
                const sent = new Set(inputs[key] || []);
                const values = new URLSearchParams({offset: String(offset), search: restoreInputs ? '' : document.getElementById(`${kind}-search`)?.value || ''});
                for (const id of sent) values.append(name, id);
                for (const [id, vehicle] of Object.entries(inputs.vanAssignments || {})) values.set(`org_vehicle_${id}`, vehicle);
                for (const id of restoreInputs?.labelFilters?.[kind] || getActiveLabelFilters(`${kind}-selection`)) values.append('label_ids', id);
                if (selectAll) values.set('select', 'all');
                pickerRequests.get(kind)?.abort();
                const controller = new AbortController();
                pickerRequests.set(kind, controller);
                try {
                    const pending = (async () => {
                        const response = await (window.authFetch || fetch)(`/api/v1/planner/${kind}`, {method: 'POST', headers: {'HX-Request': 'true', 'Content-Type': 'application/x-www-form-urlencoded'}, body: values, signal: controller.signal, beforeRecovery: async () => { if (applyAfter && !await applyAfter) throw new Error('restore abandoned'); }});
                        return {response, html: await response.text()};
                    })().catch(error => ({error}));
                    if (applyAfter && !await applyAfter) {
                        controller.abort();
                        return false;
                    }
                    const result = await pending;
                    if ('error' in result) throw result.error;
                    const {response, html} = result;
                    if (pickerRequests.get(kind) !== controller) return false;
                    if (!response.ok) { showRouteError(html, response.headers?.get('HX-Trigger')); return false; }
                    const template = document.createElement('template');
                    template.innerHTML = html;
                    const replacement = template.content.querySelector(`#${kind}-picker`);
                    if (!replacement) return false;
                    if (!restoreInputs) {
                        const existing = new Map(Array.from(current.querySelectorAll(`input[name="${name}"]`), input => [input.value, input]));
                        const incoming = new Map(Array.from(replacement.querySelectorAll(`input[name="${name}"]`), input => [input.value, input]));
                        for (const [id, input] of existing) {
                            if (input.checked === sent.has(id)) continue;
                            let next = incoming.get(id);
                            if (!next && input.checked) {
                                next = input.cloneNode(true); next.hidden = true; replacement.append(next);
                                if (kind === 'drivers') {
                                    const select = document.getElementById(`van-assignment-${id}`);
                                    if (select) { const holder = document.createElement('span'); holder.hidden = true; holder.id = `van-control-${id}`; holder.append(select.cloneNode(true)); replacement.append(holder); }
                                }
                            }
                            if (next) next.checked = input.checked;
                        }
                        if (kind === 'drivers') {
                            for (const select of current.querySelectorAll('.van-assignment-select')) {
                                if (select.value === String(inputs.vanAssignments?.[select.dataset.driverId] || '')) continue;
                                const next = replacement.querySelector(`#${select.id}`);
                                if (next) { next.replaceChildren(...Array.from(select.options, option => option.cloneNode(true))); next.value = select.value; }
                            }
                        }
                    }
                    current.replaceWith(replacement);
                    htmx.process(replacement);
                    renderVanAssignmentsPanel();
                    updateEventStats();
                    saveEventPlannerDraft();
                    return true;
                } catch (error) {
                    if (error.name !== 'AbortError') showToast('Could not load people. Please try again.', 'error');
                    return false;
                } finally { if (pickerRequests.get(kind) === controller) pickerRequests.delete(kind); }
            }

            function recomputeSelectListVisibility(listId) {
                const list = document.getElementById(listId);
                if (!list) return;
                if (list.dataset?.pageSource) {
                    if (!deferPlannerSync) void requestPlannerPicker(list.dataset.pageSource);
                    return;
                }

                const searchInput = document.querySelector(`input[data-filter-role="search"][data-list-id="${listId}"]`);
                const query = (searchInput ? searchInput.value : '').trim().toLowerCase();
                const activeLabels = new Set(getActiveLabelFilters(listId));
                const rows = list.querySelectorAll('.select-row');

                rows.forEach(row => {
                    const haystack = (row.dataset.search || row.textContent || '').toLowerCase();
                    const matchesSearch = query.length === 0 || haystack.includes(query);
                    const rowLabels = (row.dataset.labels || '').trim();
                    const labelIDs = rowLabels ? rowLabels.split(',').filter(Boolean) : [];
                    const matchesLabels = activeLabels.size === 0 || labelIDs.some(id => activeLabels.has(id));
                    row.classList.toggle('hidden', !(matchesSearch && matchesLabels));
                });
            }

            function filterSelectList(input, listId) {
                const kind = document.getElementById(listId)?.dataset?.pageSource;
                if (kind) {
                    clearTimeout(pickerSearchTimers.get(kind));
                    pickerSearchTimers.set(kind, setTimeout(() => { pickerSearchTimers.delete(kind); void requestPlannerPicker(kind); }, 250));
                    return;
                }
                recomputeSelectListVisibility(listId);
            }

            function toggleLabelFilter(button) {
                const isActive = !button.classList.contains('is-active');
                button.classList.toggle('is-active', isActive);
                button.setAttribute('aria-pressed', isActive ? 'true' : 'false');
                recomputeSelectListVisibility(button.dataset.listId);
                saveEventPlannerDraft();
            }

            function clearPlannerFilters(listId) {
                setActiveLabelFilters(listId, []);
                const searchInput = document.querySelector(`input[data-filter-role="search"][data-list-id="${listId}"]`);
                if (searchInput) searchInput.value = '';
                recomputeSelectListVisibility(listId);
                saveEventPlannerDraft();
            }

            function selectAllParticipants() {
                if (document.getElementById('participants-selection')?.dataset?.pageSource) return requestPlannerPicker('participants', 0, true);
                document.querySelectorAll('.participant-checkbox').forEach(cb => {
                    const row = cb.closest('.select-row');
                    if (row && row.classList.contains('hidden')) return;
                    cb.checked = true;
                    if (row) row.classList.add('is-selected');
                });
                updateEventStats();
                saveEventPlannerDraft();
            }

            function selectAllDrivers() {
                if (document.getElementById('drivers-selection')?.dataset?.pageSource) return requestPlannerPicker('drivers', 0, true);
                document.querySelectorAll('.driver-checkbox').forEach(cb => {
                    const row = cb.closest('.select-row');
                    if (row && row.classList.contains('hidden')) return;
                    cb.checked = true;
                    if (row) row.classList.add('is-selected');
                });
                renderVanAssignmentsPanel();
                updateEventStats();
                saveEventPlannerDraft();
            }

            function applyCheckedValues(selector, selectedValues) {
                const values = new Set((selectedValues || []).map(String));
                document.querySelectorAll(selector).forEach(input => {
                    const checked = values.has(String(input.value));
                    input.checked = checked;
                    const row = input.closest('.select-row');
                    if (row) row.classList.toggle('is-selected', checked);
                });
            }

            function read() {
                return {
                    participantIds: getCheckedInputs('.participant-checkbox').map(input => input.value),
                    driverIds: getCheckedInputs('.driver-checkbox').map(input => input.value),
                    vanAssignments: getVanAssignments(),
                };
            }

            async function restore(draft, restoreFields) {
                const form = getEventForm();
                for (const timer of pickerSearchTimers.values()) clearTimeout(timer);
                pickerSearchTimers.clear();
                form.querySelectorAll('input[data-filter-role="search"]').forEach(input => { input.value = ''; });
                const fieldsReady = Promise.resolve(restoreFields).then(() => true, () => false);
                const participants = document.getElementById('participants-selection')?.dataset?.pageSource
                    ? requestPlannerPicker('participants', 0, false, draft, fieldsReady) : fieldsReady;
                const drivers = document.getElementById('drivers-selection')?.dataset?.pageSource
                    ? requestPlannerPicker('drivers', 0, false, draft, participants) : participants;
                await restoreFields;
                if (!await participants || !await drivers) throw new Error('could not restore selected people');
                applyCheckedValues('.participant-checkbox', draft.participantIds);
                applyCheckedValues('.driver-checkbox', draft.driverIds);
                applyPlannerLabelFilters(draft.labelFilters);
                recomputeSelectListVisibility('participants-selection');
                recomputeSelectListVisibility('drivers-selection');

                renderVanAssignmentsPanel();

                if (draft.vanAssignments && typeof draft.vanAssignments === 'object') {
                    const body = new URLSearchParams();
                    getCheckedInputs('.driver-checkbox').forEach(input => body.append('driver_ids', input.value));
                    Object.entries(draft.vanAssignments).forEach(([id, vehicle]) => body.set(`org_vehicle_${id}`, String(vehicle)));
                    if (Object.keys(draft.vanAssignments).length && !document.getElementById('drivers-selection')?.dataset?.pageSource) {
                        const response = await (window.authFetch || fetch)('/api/v1/planner/vehicle-assignments', {method: 'POST', headers: {'HX-Request': 'true', 'Content-Type': 'application/x-www-form-urlencoded'}, body, signal: AbortSignal.timeout(15000)});
                        if (!response.ok) throw new Error('Vehicle assignment restoration failed');
                        const template = document.createElement('template');
                        template.innerHTML = await response.text();
                        for (const control of template.content.querySelectorAll('.van-assignment-inline')) {
                            const previous = document.getElementById(control.id);
                            if (previous && form.contains(previous)) { previous.replaceWith(control); htmx.process(control); }
                        }
                    }
                    handleVanAssignmentChange();
                } else {
                    updateEventStats();
                }
            }

            function clear(resetPlan) {
                for (const request of pickerRequests.values()) request.abort();
                pickerRequests.clear();
                for (const timer of pickerSearchTimers.values()) clearTimeout(timer);
                pickerSearchTimers.clear();
                document.querySelectorAll('.participant-checkbox, .driver-checkbox').forEach(cb => {
                    cb.checked = false;
                    const row = cb.closest('.select-row');
                    if (row) row.classList.remove('is-selected');
                });
                const form = getEventForm();
                if (form) {
                    setActiveLabelFilters('participants-selection', []);
                    setActiveLabelFilters('drivers-selection', []);
                    form.querySelectorAll('input[data-filter-role="search"]').forEach(input => {
                        input.value = '';
                    });
                    recomputeSelectListVisibility('participants-selection');
                    recomputeSelectListVisibility('drivers-selection');
                }
                resetPlan();
                renderVanAssignmentsPanel();
                updateEventStats();
            }

            function reload() {
                for (const kind of ['participants', 'drivers']) {
                    if (document.getElementById(`${kind}-selection`)?.dataset?.pageSource) void requestPlannerPicker(kind);
                }
            }

            function change(input) {
                if (!input.classList.contains('driver-checkbox') && !input.classList.contains('participant-checkbox')) return false;
                const row = input.closest('.select-row');
                if (row) row.classList.toggle('is-selected', input.checked);
                if (input.classList.contains('driver-checkbox')) renderVanAssignmentsPanel();
                updateEventStats();
                saveEventPlannerDraft();
                return true;
            }

            function initialize() {
                document.querySelectorAll('.participant-checkbox, .driver-checkbox').forEach(cb => {
                    const row = cb.closest('.select-row');
                    if (row) row.classList.toggle('is-selected', cb.checked);
                });
                updateEventStats();
            }

            function mirrorCapacityShortageVans(recalcForm) {
                const vanAssignments = {};
                recalcForm.querySelectorAll('.org-vehicle-select').forEach(source => {
                    const target = document.getElementById(`van-assignment-${source.dataset.driverId}`);
                    if (target && !target.disabled) {
                        target.innerHTML = source.innerHTML;
                        target.value = source.value;
                        const label = target.closest('.van-assignment-inline')?.querySelector('.van-assignment-current');
                        if (label) label.textContent = source.selectedOptions[0]?.textContent || 'Personal vehicle';
                    }
                    if (source.value) vanAssignments[source.dataset.driverId] = source.value;
                });
                handleVanAssignmentChange();
                return vanAssignments;
            }

            return {
                read, readFilters: getPlannerLabelFilters, restore, clear, reload,
                change, initialize, refreshStats: updateEventStats,
                mirrorCapacityShortageVans,
                vanChanged: handleVanAssignmentChange,
                search: filterSelectList, request: requestPlannerPicker,
                toggleLabel: toggleLabelFilter, clearFilters: clearPlannerFilters,
                selectAllParticipants, selectAllDrivers,
            };
        }

        function clearSelections() {
            plannerRestoreFailed = false;
            editingPlan = null;
            lastEdit = null;
            if (back) back.hidden = true;
            workspace?.classList.remove('editing');
            if (getEventForm()) getEventForm().inert = false;
            const calculate = document.getElementById('calculate-btn');
            if (calculate) calculate.disabled = false;
            const form = getEventForm();
            plannerState.invalidateCalculations();
            routeSessionOrchestrator.clear();
            deferPlannerSync = true;
            try {
                planSelection.clear(() => {
                    if (form) {
                        const routeTime = form.querySelector('input[name="route_time"]');
                        if (routeTime) routeTime.value = getDefaultRouteTimeValue();

                        const activityLocation = form.querySelector('select[name="activity_location_id"]');
                        if (activityLocation) {
                            activityLocation.value = '';
                            if (activityLocation.dataset?.onDemand) {
                                activityLocation.innerHTML = '<option value="">Choose location</option>';
                                const label = activityLocation.closest('#event-activity-location-select')?.querySelector('button span');
                                if (label) label.textContent = 'Choose location';
                            }
                            activityLocation.dispatchEvent(new Event('change', { bubbles: true }));
                        }

                        form.querySelectorAll('input[name="mode"]').forEach(input => {
                            input.checked = input.value === 'dropoff';
                        });
                        const defaultMode = form.querySelector('input[name="mode"][value="dropoff"]');
                        if (defaultMode) defaultMode.dispatchEvent(new Event('change', { bubbles: true }));
                    }
                    const resultsSection = document.getElementById('results-section');
                    const emptyResultsTemplate = document.getElementById('results-empty-state-template');
                    if (resultsSection && emptyResultsTemplate) {
                        resultsSection.innerHTML = emptyResultsTemplate.innerHTML;
                    }
                });
            } finally {
                deferPlannerSync = false;
            }
            clearEventPlannerDraft();
            swappedSaveFields = null;
            plannerState.clear();
            planSelection.reload();
        }

        function validateBeforeCalculate() {
            if (deferPlannerSync || plannerRestoreFailed) return false;
            if (editingPlan && plannerState.refresh().canSave && !routeSessionOrchestrator.requiresReload()) {
                showRoutes();
                return false;
            }
            const {participantIds: participants, driverIds: drivers} = planSelection.read();
            const activityLocation = document.querySelector('select[name="activity_location_id"]');
            const routeTime = document.querySelector('input[name="route_time"]');

            if (activityLocation && !activityLocation.value) {
                showToast('Please choose an activity location for this event.', 'warning');
                return false;
            }
            if (routeTime && !routeTime.value) {
                const selectedMode = document.querySelector('input[name="mode"]:checked');
                const message = selectedMode && selectedMode.value === 'pickup'
                    ? 'Please choose the required arrival time at the activity location.'
                    : 'Please choose the departure time from the activity location.';
                showToast(message, 'warning');
                return false;
            }

            if (participants.length === 0 && drivers.length === 0) {
                showToast('Please select at least one participant and one driver.', 'warning');
                return false;
            }
            if (participants.length === 0) {
                showToast('Please select at least one participant.', 'warning');
                return false;
            }
            if (drivers.length === 0) {
                showToast('Please select at least one driver.', 'warning');
                return false;
            }

            return true;
        }

        function setCalculateButtonLoading(isLoading) {
            const button = document.getElementById('calculate-btn');
            if (!button) return;

            button.classList.toggle('is-loading', isLoading);
        }

        document.addEventListener('change', function(e) {
            if (!getEventForm()) return;

            if (planSelection.change(e.target)) return;

            if (e.target.name === 'activity_location_id' || e.target.name === 'mode') {
                if (e.target.name === 'mode') {
                    updateRouteTimeCopy();
                }
                saveEventPlannerDraft();
                return;
            }

            if (e.target.name === 'route_time') {
                saveEventPlannerDraft();
            }
        });

        async function restoreRouteSession(session, restoredDraft) {
            var resultsSection = document.getElementById('results-section');
            if (!resultsSection) return;

            const controller = new AbortController();
            const pending = (async () => {
                const response = await (window.authFetch || fetch)('/api/v1/routes/session?session_id=' + encodeURIComponent(session.id), {
                    headers: { 'HX-Request': 'true' },
                    beforeRecovery: () => restoredDraft,
                    signal: controller.signal
                });
                return {response, html: response.status !== 204 && response.ok ? await response.text() : null};
            })().catch(error => ({error}));
            try {
                await restoredDraft;
            } catch (error) {
                controller.abort();
                throw error;
            }
            const restore = plannerState.beginRestore(session);
            restore.signal.addEventListener('abort', () => controller.abort(), {once: true});
            const deadline = setTimeout(() => controller.abort(new DOMException('The operation timed out.', 'TimeoutError')), 15000);
            try {
                const result = await pending;
                if (restore.signal.aborted) return;
                if ('error' in result) throw result.error;
                const {response, html} = result;
                if ([204, 404, 410].includes(response.status)) {
                    showToast('That route plan expired. Calculate routes again.', 'warning');
                    plannerState.clear();
                    return;
                }
                if (!response.ok) throw new Error('Route restore returned HTTP ' + response.status);
                if (html) {
                    installRouteResults({ target: resultsSection, html, htmx, afterRender: refreshResultsView });
                    restore.commit(getSessionId());
                }
            } catch (err) {
                if (err.name !== 'AbortError') {
                    console.warn('Failed to restore route session', err);
                    showToast('Could not restore your routes. Check your connection and try again.', 'error');
                }
            } finally {
                clearTimeout(deadline);
                restore.finish();
            }
        }

        if (getEventForm()) {
            const restoredDraft = restoreEventPlannerDraft();
            planSelection.initialize();
            updateRouteTimeCopy();
            ensureDefaultRouteTime();

            const activeSession = plannerState.restoreCandidate();
            const ready = restoredDraft.then(() => planSelection.refreshStats());
            (activeSession ? restoreRouteSession(activeSession, ready) : ready)
                .catch(() => showToast('Could not restore your draft. Reload or use Clear all to continue.', 'error'))
                .finally(() => document.documentElement?.classList.remove('planner-restoring'));

            function readCapacityShortageFingerprint(recalcForm) {
                const hidden = name => Array.from(recalcForm.querySelectorAll(`input[name="${name}"]`))
                    .map(input => input.value);
                const single = name => recalcForm.querySelector(`input[name="${name}"]`);
                return fingerprintInputs({
                    activityLocationId: single('activity_location_id')?.value || '',
                    participantIds: hidden('participant_ids'),
                    driverIds: hidden('driver_ids'),
                    mode: single('mode')?.value || 'dropoff',
                    routeTime: single('route_time')?.value || '',
                    vanAssignments: planSelection.mirrorCapacityShortageVans(recalcForm),
                });
            }

            document.body.addEventListener('htmx:beforeRequest', function(event) {
                const detail = event.detail;
                const elt = detail && detail.elt;
                if (!elt) return;

                if (elt.id === 'calculate-btn') {
                    plannerState.abortRestore();
                    plannerState.trackCalculation(detail.xhr, readPlannerFingerprint());
                    setCalculateButtonLoading(true);
                    return;
                }

                const recalcForm = elt.id === 'recalc-form' || elt.id === 'recalc-btn'
                    ? document.getElementById('recalc-form')
                    : null;
                if (recalcForm) {
                    plannerState.abortRestore();
                    plannerState.trackCalculation(detail.xhr, readCapacityShortageFingerprint(recalcForm));
                }
            });

            document.body.addEventListener('htmx:afterRequest', function(event) {
                applyPlanStateAffordance(plannerState.getSnapshot().status);
                const elt = event.detail && event.detail.elt;
                if (elt && elt.id === 'calculate-btn') {
                    setCalculateButtonLoading(false);
                }
            });

            document.body.addEventListener('htmx:beforeSwap', function(event) {
                const target = event.detail && event.detail.target;
                if (!target || target.id !== 'results-section') return;

                if (!plannerState.shouldSwapCalculation(event.detail.xhr)) {
                    event.detail.shouldSwap = false;
                    return;
                }

                if (plannerState.getSnapshot().hasBeenSaved) {
                    swappedSaveFields = null;
                    return;
                }

                swappedSaveFields = snapshotSaveFields(target) || swappedSaveFields;
            });

            document.body.addEventListener('htmx:afterSwap', function(event) {
                const target = event.detail && event.detail.target;
                if (!target) return;

                if (target.id === 'results-section') {
                    if (swappedSaveFields && restoreSaveFields(target, swappedSaveFields)) {
                        swappedSaveFields = null;
                    }
                    lastEdit = null;
                    if (workspace) showRoutes();
                    plannerState.commitCalculation(event.detail.xhr, getSessionId());
                    refreshEtas();
                    return;
                }

                if (target.id !== 'save-result') return;

                if (target.querySelector('.alert-success')) {
                    clearEventPlannerDraft();
                    swappedSaveFields = null;
                    plannerState.markSaved();
                    lastEdit = null;
                    syncUndo();
                }
            });
        }

        root.editPlan = editPlan;
        root.toggleRoute = toggleRoute;
        root.undoRoute = undoRoute;
        root.showToast = showToast;
        root.openRouteEditor = openRouteEditor;
        root.submitRouteEditor = submitRouteEditor;
        root.moveParticipant = moveParticipant;
        root.swapDrivers = swapDrivers;
        root.resetRoutes = resetRoutes;
        root.addUnusedDriver = addUnusedDriver;
        root.showRouteTimings = showRouteTimings;
        root.copyRoute = copyRoute;
        root.copyAllRoutes = copyAllRoutes;
        root.previewRoute = previewRoute;
        document.addEventListener('DOMContentLoaded', () => applyLocalEventDate(document));
        document.addEventListener('htmx:afterSettle', event => applyLocalEventDate(event.target || document));
        root.handleVanAssignmentChange = planSelection.vanChanged;
        root.filterSelectList = planSelection.search;
        root.requestPlannerPicker = planSelection.request;
        root.toggleLabelFilter = planSelection.toggleLabel;
        root.clearPlannerFilters = planSelection.clearFilters;
        root.selectAllParticipants = planSelection.selectAllParticipants;
        root.selectAllDrivers = planSelection.selectAllDrivers;
        root.clearSelections = clearSelections;
        root.validateBeforeCalculate = validateBeforeCalculate;

    }

    if (root && root.document) {
        if (root.document.readyState === 'loading') {
            root.document.addEventListener('DOMContentLoaded', bootBrowser, { once: true });
        } else {
            bootBrowser();
        }
    }

    function localISODate(date) {
        const pad = value => String(value).padStart(2, '0');
        return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
    }

    function applyLocalEventDate(scope, now = new Date()) {
        if (!scope || typeof scope.querySelectorAll !== 'function') return 0;
        const inputs = scope.querySelectorAll('input[type="date"][name="event_date"]');
        inputs.forEach(input => {
            if (!input.dataset.userEdited) input.value = localISODate(now);
            input.addEventListener('input', () => { input.dataset.userEdited = '1'; }, { once: true });
        });
        return inputs.length;
    }

    return {
        createPlannerState,
        createRouteHandoff,
        applyLocalEventDate,
        createRouteSessionOrchestrator,
        installRouteResults,
        localISODate,
        preserveTimings,
        refreshRouteTotals,
        sanitizeVanAssignments,
        summarizeMeasuredCards,
    };
});
