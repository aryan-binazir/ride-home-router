(async function () {
    const retry = document.getElementById('auth-retry');
    if (retry) retry.addEventListener('click', () => location.reload());
    const status = document.getElementById('auth-status');
    function showStatus(text) {
        if (!status) return;
        status.textContent = text;
        status.hidden = false;
    }
    function showDenied() {
        const email = window.Clerk?.user?.primaryEmailAddress?.emailAddress;
        const heading = document.getElementById('auth-heading');
        const emailLabel = document.getElementById('auth-email');
        if (heading) heading.hidden = false;
        if (emailLabel) {
            emailLabel.textContent = email || '';
            emailLabel.hidden = !email;
        }
        showStatus(email ? "Ask your organizer to approve this email."
            : "Ask your organizer for access.");
    }
    let recovery;
    function showRecovery(text) {
        if (!recovery) {
            recovery = document.createElement('p');
            recovery.setAttribute('role', 'alert');
            recovery.className = 'auth-recovery';
            document.body.prepend(recovery);
        }
        recovery.textContent = text + ' ';
        const link = document.createElement('a');
        link.href = '/sign-in';
        link.target = '_blank';
        link.rel = 'noopener';
        link.textContent = 'Sign in in another tab, then retry here.';
        recovery.appendChild(link);
    }
    async function refreshedSessionToken() {
        try {
            return await window.Clerk.session.getToken({skipCache: true});
        } catch (_) {
            return null;
        }
    }
    window.authFetch = async function (url, {beforeRecovery, ...options} = {}) {
        if (new URL(url, location.href).origin !== location.origin) {
            throw new Error('Authenticated requests must stay on this site.');
        }
        let response = await fetch(url, options);
        if (response.status === 401 && window.Clerk?.session) {
            const token = await refreshedSessionToken();
            if (token) {
                const headers = new Headers(options.headers);
                headers.set('Authorization', 'Bearer ' + token);
                response = await fetch(url, {...options, headers});
            }
        }
        if (response.status === 401 || response.status === 403) {
            if (beforeRecovery) await beforeRecovery();
            const text = response.status === 401 ? 'Your sign-in expired.' : 'Your account does not have access.';
            showRecovery(text);
            throw new Error(text + ' Your change was not saved.');
        }
        return response;
    };
    try {
        let config = document.querySelector('meta[name="rhr-auth-config"]')?.dataset;
        if (config) {
            config = {publishableKey: config.publishableKey, scriptURL: config.scriptUrl};
        } else {
            const response = await fetch('/auth/config', {cache: 'no-store'});
            if (!response.ok) throw new Error('Authentication unavailable');
            config = await response.json();
        }
        const loadScript = (url, key) => new Promise((resolve, reject) => {
            const script = document.createElement('script');
            script.src = url;
            script.crossOrigin = 'anonymous';
            if (key) script.dataset.clerkPublishableKey = key;
            script.onload = resolve;
            script.onerror = reject;
            document.head.appendChild(script);
        });
        const signIn = location.pathname === '/sign-in';
        const ready = Promise.all([
            loadScript(config.scriptURL, config.publishableKey),
            signIn && loadScript(new URL('/npm/@clerk/ui@1/dist/ui.browser.js', config.scriptURL).href),
        ]).then(() => window.Clerk.load(signIn ? {ui: {ClerkUI: window.__internal_ClerkUICtor}} : undefined));
        const signOutButtons = document.querySelectorAll('[data-sign-out]');
        signOutButtons.forEach(button => {
            button.addEventListener('click', async () => {
                try {
                    await ready;
                    await window.Clerk.signOut({redirectUrl: '/sign-in'});
                } catch (_) {
                    if (signIn) showStatus('Could not sign out. Try again.');
                    else showRecovery('Could not sign out.');
                }
            });
        });
        await ready;
        if (!signIn) return;
        signOutButtons.forEach(button => { button.hidden = !window.Clerk.user; });
        if (new URL(location.href).searchParams.get('denied') === '1') showDenied();
        if (window.Clerk.user) {
            const check = await fetch('/api/v1/settings', {cache: 'no-store'});
            if (check.ok) { location.replace('/'); return; }
            if (check.status === 403) showDenied();
            else if (status?.hidden !== false) showStatus('Sign-in is temporarily unavailable. Try again.');
            if (retry && check.status !== 403) retry.hidden = false;
            return;
        }
        window.Clerk.mountSignIn(document.getElementById('clerk-sign-in'), {
            appearance: {
                options: {showOptionalFields: true},
                variables: {
                    colorPrimary: 'var(--accent)',
                    colorForeground: 'var(--ink)',
                    colorMutedForeground: 'var(--ink-2)',
                    colorBackground: 'var(--pane)',
                    colorInput: 'var(--field)',
                    colorInputForeground: 'var(--ink)',
                    colorNeutral: 'var(--ink)',
                    colorDanger: 'var(--danger)',
                    fontFamily: 'inherit',
                    fontSize: '0.9375rem',
                    borderRadius: '0.5rem',
                },
                elements: {
                    rootBox: 'login-clerk-root',
                    cardBox: 'login-clerk-box',
                    card: 'login-clerk-card',
                    headerTitle: 'login-clerk-title',
                    headerSubtitle: 'login-clerk-subtitle',
                    socialButtonsBlockButton: 'login-google-button',
                    footer: 'login-clerk-footer',
                },
            },
            routing: 'hash',
            forceRedirectUrl: '/',
            signUpForceRedirectUrl: '/',
            withSignUp: true,
            transferable: true,
        });
    } catch (_) {
        if (location.pathname === '/sign-in') showStatus('Sign-in is temporarily unavailable. Try again.');
        else showRecovery('Could not reach the sign-in service. Your changes may not save.');
        if (retry) retry.hidden = false;
    }
})();
