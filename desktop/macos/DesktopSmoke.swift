import AppKit
import WebKit

// Opt-in CI automation of the packaged UI; no direct API writes or fake replies.
enum DesktopSmoke {
    static let requestedTheme: String? = {
        guard let theme = ProcessInfo.processInfo.environment["CLOUD_HARNESS_SMOKE_THEME"],
              ["light", "dark"].contains(theme) else { return nil }
        return theme
    }()
    static let bootstrap = """
    {
        const requestedTheme = '\(requestedTheme ?? "")';
        const checkCatalog = \(ProcessInfo.processInfo.environment["CLOUD_HARNESS_SMOKE_CATALOG"] == "1" ? "true" : "false");
        const reads = new Set();
        const original = window.fetch;
        window.fetch = async function (...args) {
            const response = await original.apply(this, args);
            const url = new URL(response.url, location.href);
            if (response.ok && url.origin === location.origin) reads.add(url.pathname);
            return response;
        };
        const controls = () => [...document.querySelectorAll('button, [role=tab], nav a')]
            .filter(el => el.getClientRects().length && !el.disabled && !el.closest('[inert]'));
        function navigate(labels) {
            const match = controls().find(el => labels.includes((el.textContent || '').trim()) ||
                labels.includes(el.getAttribute('aria-label')));
            if (match) match.click();
            return Boolean(match);
        }
        // Normalize the browser's color serialization before comparing design tokens.
        function srgb(value) {
            const ctx = document.createElement('canvas').getContext('2d');
            ctx.fillStyle = value;
            ctx.fillRect(0, 0, 1, 1);
            return [...ctx.getImageData(0, 0, 1, 1).data].join(',');
        }
        function assertStyle(el, property, expected) {
            const value = getComputedStyle(el).getPropertyValue(property);
            const actual = property.endsWith('color') ? srgb(value) : value;
            if (actual !== expected) throw new Error(el.tagName + ' ' + property + ': ' + actual + ' != ' + expected);
        }
        function inputText(value) {
            const input = document.querySelector('.composer textarea');
            input.focus();
            Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(input, value);
            input.dispatchEvent(new Event('input', { bubbles: true }));
        }
        let step = 'start';
        let appearanceAttempts = 0;
        window.__cloudHarnessSmokeCaptured = '';
        const capture = name => window.__cloudHarnessSmokeCaptured === name;
        const prompt = '云端 Mac 桌面验收：请确认聊天界面可以发送消息。';
        window.__cloudHarnessSmokeStep = () => {
            const main = document.querySelector('#root main');
            if (!main || !reads.has('/v1/sessions')) return 'chat';
            if (step === 'start' && main.querySelector('.welcome .composer textarea')) {
                const theme = document.documentElement.dataset.theme;
                if (requestedTheme) {
                    const dark = requestedTheme === 'dark';
                    const background = selector => srgb(getComputedStyle(document.querySelector(selector)).backgroundColor);
                    const sidebar = background('.sidebar'), canvas = background('.app');
                    if (requestedTheme !== theme || sidebar !== (dark ? '23,23,23,255' : '249,249,249,255') ||
                        canvas !== (dark ? '33,33,33,255' : '255,255,255,255')) {
                        if (++appearanceAttempts > 12) {
                            if (!capture('appearance-mismatch')) return 'capture:appearance-mismatch';
                            return 'mismatch:' + [requestedTheme, theme, sidebar, canvas].join(' / ');
                        }
                        const appearance = document.querySelector('select[aria-label="外观"]');
                        if (appearance && requestedTheme !== theme) {
                            appearance.value = requestedTheme;
                            appearance.dispatchEvent(new Event('change', { bubbles: true }));
                        }
                        return 'appearance';
                    }
                    const send = main.querySelector('.welcome .send:disabled');
                    if (!send) throw new Error('Empty composer should have a disabled send button');
                    assertStyle(send, 'background-color', dark ? '54,54,54,255' : '234,234,234,255');
                    assertStyle(send, 'opacity', '1');
                    const icon = send.querySelector('svg');
                    if (Number.parseFloat(getComputedStyle(icon).strokeWidth) !== 1.75 ||
                        icon.getBoundingClientRect().width !== 14) throw new Error('Unexpected send icon metrics');
                }
                if (!capture('01-new-chat')) return 'capture:01-new-chat';
                const input = main.querySelector('.composer textarea');
                input.focus();
                Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(input, prompt);
                input.dispatchEvent(new Event('input', { bubbles: true }));
                step = 'send';
                return 'chat';
            }
            if (step === 'send') {
                const input = main.querySelector('.composer textarea');
                const send = main.querySelector('button[aria-label="发送"]');
                if (input?.value === prompt && send && !send.disabled) {
                    send.click();
                    step = 'reply';
                }
                return 'chat';
            }
            if (step === 'reply') {
                const reply = main.querySelector('.turn-final');
                const complete = main.textContent.includes('工作已完成');
                if (!reply?.textContent.includes('Mock answer: ' + prompt) || !complete) return 'chat';
                if (!capture('02-chat-completed')) return 'capture:02-chat-completed';
                console.log('Desktop smoke: editable composer submitted; completed mock reply matched exactly');
                if (navigate(['设置'])) step = 'settings';
                return 'settings';
            }
            if (step === 'settings' && main.querySelector('nav[aria-label="设置类别"]')) {
                if (reads.has('/v1/providers') && main.querySelector('.page-empty .primary')) {
                    const selected = main.querySelector('nav[aria-label="设置类别"] [role="radio"][aria-checked="true"]');
                    assertStyle(selected, 'font-size', '13px');
                    assertStyle(selected, 'font-weight', '500');
                    assertStyle(selected, 'color', '23,23,23,255');
                    assertStyle(selected.querySelector('.segment-thumb'), 'background-color', '255,255,255,255');
                    if (!capture('03-settings')) return 'capture:03-settings';
                    if (navigate(['扩展'])) step = 'skills';
                }
                return 'settings';
            }
            if (step === 'skills' && main.querySelector('.skill-settings input[type=file]')) {
                if (reads.has('/v1/skill-definitions') && main.querySelector('.skill-settings .page-empty .primary')) {
                    if (!capture('04-skills')) return 'capture:04-skills';
                    if (checkCatalog) {
                        if (navigate(['发现技能'])) step = 'skill-results';
                    }
                    else if (navigate(['MCP 服务'])) step = 'mcp';
                }
                return 'skills';
            }
            if (step === 'mcp' && main.querySelector('.mcp-settings .page-empty .primary') && reads.has('/v1/mcp/servers')
                && reads.has('/v1/mcp/management')) {
                if (!capture('05-mcp')) return 'capture:05-mcp';
                if (checkCatalog) {
                    if (navigate(['发现 MCP'])) step = 'mcp-results';
                }
                else if (navigate(['Skills'])) step = 'new-skill';
                return step;
            }
            if (step === 'skill-results' || step === 'mcp-results') {
                const area = main.querySelector('.catalog');
                const first = area?.querySelector('.catalog-result');
                const alert = area?.querySelector('[role=alert]');
                // Public catalogs can be unavailable. Preserve the actual
                // error screen separately from a successful search capture.
                const empty = area?.querySelector('.catalog-results [role=status]');
                if (!first && !alert && !empty) return step;
                const name = (step === 'skill-results' ? '09-skill-catalog' : '10-mcp-catalog') +
                    (alert ? '-unavailable' : empty ? '-empty' : '');
                if (!capture(name)) return 'capture:' + name;
                if (first && step === 'skill-results') {
                    const field = area.querySelector('input[type=search]');
                    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(field, 'specify');
                    field.dispatchEvent(new Event('input', { bubbles: true }));
                    step = 'submit-skill-query';
                    return step;
                }
                if (first && step === 'mcp-results') {
                    const upstream = area.querySelector('[data-key="io.github.upstash/context7"]');
                    if (upstream) { upstream.click(); step = 'mcp-detail'; return step; }
                }
                if (navigate(['返回管理'])) step = step === 'skill-results' ? 'goto-mcp' : 'goto-skills';
                return step;
            }
            if (step === 'submit-skill-query' && navigate(['搜索'])) { step = 'find-skill'; return step; }
            if (step === 'find-skill') {
                const area = main.querySelector('.catalog');
                const selected = area.querySelector('[data-key="mardemsean/specify"]');
                if (selected) { selected.click(); step = 'skill-preview'; }
                else if ((area.querySelector('.catalog-results') || area.querySelector('[role=alert]')) && navigate(['返回管理'])) step = 'goto-mcp';
                return step;
            }
            if (step === 'skill-preview') {
                const review = main.querySelector('.catalog [aria-label="审核版本"]');
                const install = controls().find(el => el.textContent.trim() === '导入技能');
                if (review && install && review.querySelector('details pre')?.textContent.includes('SKILL.md')) {
                    if (!capture('11-skill-preview')) return 'capture:11-skill-preview';
                    install.click(); step = 'imported';
                } else if (review?.querySelector('[role=alert], details') && navigate(['返回结果'])) step = 'back-from-skills';
                return step;
            }
            if (step === 'imported' && main.querySelector('.skill-settings [role=status]')?.textContent.includes('已保存项目技能')) {
                if (!capture('12-imported-skill')) return 'capture:12-imported-skill';
                step = 'goto-mcp';
            }
            if (step === 'back-from-skills' && navigate(['返回管理'])) { step = 'goto-mcp'; return step; }
            if (step === 'mcp-detail') {
                if (navigate(['配置连接'])) step = 'mcp-prefill';
                else if (navigate(['返回结果'])) step = 'back-from-mcp';
                return step;
            }
            if (step === 'mcp-prefill' && main.querySelector('.mcp-form input[name=url]')?.value) {
                if (!capture('13-mcp-configuration')) return 'capture:13-mcp-configuration';
                if (navigate(['取消'])) step = 'goto-skills';
                return step;
            }
            if (step === 'back-from-mcp' && navigate(['返回管理'])) { step = 'goto-skills'; return step; }
            if (step === 'goto-mcp' && navigate(['MCP 服务'])) { step = 'mcp'; return step; }
            if (step === 'goto-skills' && navigate(['Skills'])) { step = 'new-skill'; return step; }
            if (step === 'new-skill' && navigate(['新建技能'])) step = 'skill-editor';
            if (step === 'skill-editor') {
                const input = main.querySelector('.skill-settings-form textarea');
                if (!input) return step;
                const save = input.form.querySelector('button[type="submit"]').getBoundingClientRect();
                if (save.bottom > window.innerHeight || save.top < 0) throw new Error('New skill Save button is outside the initial viewport');
                input.focus();
                Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value').set.call(input, prompt);
                input.dispatchEvent(new Event('input', { bubbles: true }));
                if (navigate(['MCP 服务'])) step = 'switch-back';
                return step;
            }
            if (step === 'switch-back' && navigate(['Skills'])) { step = 'verify-draft'; return step; }
            if (step === 'verify-draft') {
                const input = main.querySelector('.skill-settings-form textarea');
                if (input?.getClientRects().length && input.value === prompt) {
                    if (!capture('06-skill-draft')) return 'capture:06-skill-draft';
                    if (navigate(['返回会话'])) step = 'inspect';
                }
                return step;
            }
            if (step === 'inspect' && navigate(['运行详情'])) { step = 'drawer'; return step; }
            if (step === 'drawer' && document.querySelector('.inspector .run-changes') &&
                [...reads].some(path => path.endsWith('/trace'))) {
                if (!capture('07-run-details')) return 'capture:07-run-details';
                if (navigate(['关闭运行详情'])) step = 'open-stats';
                return step;
            }
            if (step === 'open-stats' && navigate(['观测'])) { step = 'stats'; return step; }
            if (step === 'stats' && main.querySelector('.stat-grid') &&
                reads.has('/v1/stats') && reads.has('/v1/doctor')) {
                if (!capture('08-observability')) return 'capture:08-observability';
                if (!requestedTheme) return 'done';
                if (navigate(['新对话'])) step = 'isolated-plan';
                return step;
            }
            if (step === 'isolated-plan') {
                const mode = main.querySelector('.workspace-choice select');
                if (!mode || !navigate(['添加上下文或设置计划'])) return step;
                mode.value = 'isolated';
                mode.dispatchEvent(new Event('change', { bubbles: true }));
                step = 'choose-plan';
            }
            if (step === 'choose-plan' && navigate(['只读计划'])) {
                inputText('@mcp');
                step = 'read-resources';
            }
            if (step === 'read-resources' && main.querySelector('[aria-label="选择 MCP 资源"] [role=status]')?.textContent.includes('没有提供')) {
                if (!capture('15-mcp-resources')) return 'capture:15-mcp-resources';
                if (navigate(['关闭'])) step = 'mention-file';
                return step;
            }
            if (step === 'mention-file' && !main.querySelector('[aria-label="选择 MCP 资源"]')) {
                inputText('@notes');
                step = 'choose-file';
                return step;
            }
            if (step === 'choose-file' && navigate(['notes.txt'])) {
                step = 'attach-image';
                return step;
            }
            if (step === 'attach-image' && main.querySelector('[aria-label="移除文件 notes.txt"]')) {
                const picker = main.querySelector('input[type=file][aria-label="上传截图或照片"]');
                const png = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC';
                const bytes = Uint8Array.from(atob(png), letter => letter.charCodeAt(0));
                const transfer = new DataTransfer();
                transfer.items.add(new File([bytes], 'preview.png', {type:'image/png'}));
                picker.files = transfer.files;
                picker.dispatchEvent(new Event('change', {bubbles:true}));
                step = 'describe-plan';
                return step;
            }
            if (step === 'describe-plan' && main.querySelector('[aria-label="移除图片 preview.png"]')) {
                if (!capture('18-plan-context')) return 'capture:18-plan-context';
                inputText('请规划这个工作区的下一步');
                step = 'send-plan';
                return step;
            }
            if (step === 'plan-complete') {
                const problem = main.querySelector('.flash[role=alert], .run-error, .submit-error');
                if (problem) throw new Error(problem.textContent.slice(0, 350));
            }
            if (step === 'send-plan' && navigate(['发送'])) step = 'plan-complete';
            if (step === 'plan-complete' && main.querySelector('.run-turn[data-status=COMPLETED] .wait-actions') &&
                main.querySelector('.session-workspace')) {
                main.querySelector('.session-workspace').open = true;
                if (!capture('16-isolated-plan')) return 'capture:16-isolated-plan';
                if (navigate(['开始实施'])) step = 'verify-implementation';
            }
            if (step === 'verify-implementation' && main.querySelectorAll('.run-turn[data-status=COMPLETED]').length === 2) {
                if (!capture('17-implementation')) return 'capture:17-implementation';
                return 'done';
            }
            if (step === 'plan-complete') return step + ' ' + (main.querySelector('.run-turn')?.dataset.status || 'pending') + ' ' + (main.querySelector('.session-workspace summary, .workspace-current')?.textContent || '') + ' ' + (main.querySelector('[role=alert]')?.textContent || '').slice(0, 250);
            return step;
        };
    }
    """

    // Try WindowServer first. A runner without Screen Recording permission may
    // require the explicitly labelled AppKit + WKWebView snapshot fallback.
    @MainActor
    static func capture(_ name: String, view: WKWebView, completion: @escaping (Bool) -> Void) {
        let stages: Set<String> = ["01-new-chat", "02-chat-completed", "03-settings", "04-skills", "05-mcp",
                                   "06-skill-draft", "07-run-details", "08-observability", "appearance-mismatch",
                                   "09-skill-catalog", "10-mcp-catalog", "09-skill-catalog-unavailable", "10-mcp-catalog-unavailable",
                                   "09-skill-catalog-empty", "10-mcp-catalog-empty", "11-skill-preview", "12-imported-skill", "13-mcp-configuration",
                                   "14-local-browser", "15-mcp-resources", "16-isolated-plan", "17-implementation", "18-plan-context"]
        guard stages.contains(name) else { completion(false); return }
        // Existing command-line smoke callers need no screenshot directory.
        guard let directory = ProcessInfo.processInfo.environment["CLOUD_HARNESS_SMOKE_EVIDENCE"],
              !directory.isEmpty else { completion(true); return }
        guard let window = view.window else { completion(false); return }
        let folder = URL(fileURLWithPath: directory, isDirectory: true)
        do { try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true) }
        catch { completion(false); return }
        let output = folder.appendingPathComponent(name + ".png")
        let screen = window.screen
        print("Desktop smoke capture: \(name); window=\(window.frame); screen=\(String(describing: screen?.frame)); scale=\(window.backingScaleFactor); appearance=\(window.effectiveAppearance.name.rawValue)")
        let process = Process()
        process.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
        process.arguments = ["-x", "-l", String(window.windowNumber), output.path]
        do {
            try process.run()
            process.waitUntilExit()
            if process.terminationStatus == 0, let image = NSImage(contentsOf: output), image.size.width > 100 {
                print("Desktop smoke capture: \(name) source=WindowServer screencapture")
                completion(true)
                return
            }
        } catch { print("Desktop smoke screencapture unavailable: \(error)") }
        guard let frame = window.contentView?.superview,
              let bitmap = frame.bitmapImageRepForCachingDisplay(in: frame.bounds) else {
            completion(false); return
        }
        frame.cacheDisplay(in: frame.bounds, to: bitmap)
        let webRect = view.convert(view.bounds, to: frame)
        view.takeSnapshot(with: nil) { snapshot, error in
            guard let snapshot, error == nil else { completion(false); return }
            let image = NSImage(size: frame.bounds.size)
            image.lockFocus()
            NSImage(cgImage: bitmap.cgImage!, size: frame.bounds.size).draw(in: frame.bounds)
            snapshot.draw(in: webRect)
            image.unlockFocus()
            guard let tiff = image.tiffRepresentation, let result = NSBitmapImageRep(data: tiff),
                  let png = result.representation(using: .png, properties: [:]) else {
                completion(false); return
            }
            do {
                try png.write(to: output)
                print("Desktop smoke capture: \(name) source=AppKit frame cache + WKWebView.takeSnapshot; webRect=\(webRect)")
                completion(true)
            } catch { completion(false) }
        }
    }
}
