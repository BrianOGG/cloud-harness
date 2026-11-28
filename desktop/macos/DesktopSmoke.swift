// Opt-in checks run inside the packaged WebKit page. Exercise existing read-only
// UI paths and observe their real HTTP responses, without starting a model run.
enum DesktopSmoke {
    static let bootstrap = """
    {
        const reads = new Set();
        const original = window.fetch;
        window.fetch = async function (...args) {
            const response = await original.apply(this, args);
            const url = new URL(response.url, location.href);
            if (response.ok && url.origin === location.origin) reads.add(url.pathname);
            return response;
        };
        const controls = () => [...document.querySelectorAll('button, [role=tab], nav a')];
        function navigate(labels) {
            const match = controls().find(el => labels.includes((el.textContent || '').trim()) ||
                labels.includes(el.getAttribute('aria-label')));
            if (match) match.click();
            return Boolean(match);
        }
        window.__cloudHarnessSmokeStep = () => {
            const main = document.querySelector('#root main');
            if (!main || !reads.has('/v1/sessions')) return 'chat';
            if (main.querySelector('.composer')) {
                navigate(['设置']);
                return 'settings';
            }
            if (main.querySelector('nav[aria-label="设置类别"]')) {
                if (reads.has('/v1/providers')) navigate(['扩展']);
                return 'settings';
            }
            if (main.querySelector('.skill-settings input[type=file]')) {
                if (reads.has('/v1/skill-definitions')) navigate(['MCP 服务']);
                return 'skills';
            }
            if (main.querySelector('.mcp-settings') && reads.has('/v1/mcp/servers')
                && reads.has('/v1/mcp/management')) return 'done';
            return 'mcp';
        };
    }
    """
}
