// Sandboxed <droid-visualization> rendering on the phone's web build: HTML/JS
// fragments run inside a sandboxed iframe, size to their content, and never
// leak raw tag text into the transcript.
import { assistantMessage, session, userMessage } from '@droi/fake-daemon/scenario'
import { expect, pairPhone, pickSession, test } from './fixtures'

const VIS_REPLY = [
  '二、最重要的发现',
  '',
  '同一条船，模型是否保留了这组出发港与目的港的历史记录，对结果影响非常大。',
  '',
  '<droid-visualization>',
  '<div id="ais-od-replay" class="vis-card vis-stack">',
  '<div class="vis-title">缺少历史港口对时，预测准确率明显下降</div>',
  '<div class="vis-subtitle">半程 Top-1，2026 年 11 月冻结样本</div>',
  '<div class="vis-legend"><span class="vis-legend-item"><span class="vis-swatch" style="--swatch:var(--vis-slot-1)"></span>有历史港口对</span><span class="vis-legend-item"><span class="vis-swatch" style="--swatch:var(--vis-slot-2)"></span>无历史港口对</span></div>',
  '<div id="od-results"></div>',
  '</div>',
  '<script>',
  'const rows=[["全量",78.01,27.23],["全量远洋",76.55,20.87],["Silver",82.10,30.41],["Silver 远洋",80.69,22.32]];',
  'const target=document.getElementById("od-results");',
  'for(const [name,a,b] of rows){',
  '  const row=document.createElement("div");row.style.cssText="display:grid;grid-template-columns:88px 1fr;align-items:center;margin:12px 0;font-size:12px;";',
  '  const label=document.createElement("div");label.textContent=name;row.append(label);',
  '  const bars=document.createElement("div");',
  '  [a,b].forEach((v,i)=>{const line=document.createElement("div");line.style.cssText="display:flex;gap:6px;align-items:center;height:22px;";const bar=document.createElement("div");bar.style.cssText=`width:${v*.86}%;height:13px;border-radius:2px;background:var(--vis-slot-${i+1})`;bar.setAttribute("data-tooltip",`${name} · ${i?"无":"有"}历史港口对: ${v.toFixed(2)}%`);const value=document.createElement("span");value.textContent=v.toFixed(2)+"%";line.append(bar,value);bars.append(line);});',
  '  row.append(bars);target.append(row);',
  '}',
  '</script>',
  '</droid-visualization>',
  '',
  '结论已更新。',
].join('\n')

test.describe('Droid visualizations', () => {
  test.use({
    scenario: {
      sessions: [
        session('AIS Replay', '/Users/dev/ais', [
          userMessage('总结回放结果'),
          assistantMessage(VIS_REPLY),
        ]),
      ],
    },
  })

  test('renders a <droid-visualization> HTML/JS chart in place and auto-sizes it', async ({
    page,
    fakeDaemon,
  }) => {
    await pairPhone(page, fakeDaemon)
    await pickSession(page, /AIS Replay/)

    const transcript = page.getByRole('log', { name: 'Transcript' })
    await expect(transcript).toContainText('结论已更新。')
    await expect(transcript).not.toContainText('<droid-visualization>')
    await expect(transcript).not.toContainText('document.createElement')

    const iframe = transcript.locator('iframe[title="缺少历史港口对时，预测准确率明显下降"]')
    await expect(iframe).toBeVisible()

    const frame = iframe.contentFrame()
    await expect(frame.locator('.vis-title')).toHaveText('缺少历史港口对时，预测准确率明显下降')
    await expect(frame.locator('#od-results')).toContainText('全量远洋')
    await expect(frame.locator('#od-results')).toContainText('78.01%')
    await expect(frame.locator('#od-results')).toContainText('Silver 远洋')

    await expect
      .poll(async () => {
        const box = await iframe.boundingBox()
        return box?.height ?? 0
      })
      .toBeGreaterThan(240)
  })
})
