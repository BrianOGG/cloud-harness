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
        let opened = false, sawMCP = false, sawSkills = false;
        window.__cloudHarnessSmokeStep = () => {
            if (!opened) {
                if (!reads.has('/v1/sessions') || !document.querySelector('#root .composer')) return 'chat';
                opened = navigate(['设置']);
                return 'settings';
            }
            const main = document.querySelector('#root main');
            if (!main) return 'settings';
            if (reads.has('/v1/mcp/servers') && main.textContent.includes('MCP')) sawMCP = true;
            if (reads.has('/v1/skill-definitions') && main.querySelector('input[type=file]')) sawSkills = true;
            if (sawMCP && sawSkills) return 'done';
            if (!sawMCP && !main.querySelector('.mcp-settings')) navigate(['MCP', 'MCP 服务', 'MCP 管理']);
            if (sawMCP && !sawSkills && !main.querySelector('.skill-settings')) navigate(['技能', '技能管理', 'Skills']);
            return !sawMCP ? 'mcp' : 'skills';
        };
    }
    """
}
