// Pair Received uses the editable single-card layout in both presentations. Leave demo ratings unchanged.
process.env.CHECKPOINT='EXPLANATION-GUIDE-FEEDBACK-001';
import fs from 'node:fs';
import assert from 'node:assert/strict';
const out=new URL('../../../../../.e2e-artifacts/qa/general/EXPLANATION-GUIDE-001-20260930/',import.meta.url).pathname;
const {p,browser,menu}=await import('./session.mjs');
const checks=[],errors=[];p.on('pageerror',e=>errors.push(e.message));
async function checkEditor(editor) {
  const slider = editor.locator('.rate__slider');
  await slider.waitFor({state: 'visible'});
  assert(await slider.isEnabled());
  assert(await editor.locator('.rate__commit').isVisible());
  assert(await editor.locator('.rate__details').isVisible());
  const initial = Number(await slider.inputValue());
  const changed = initial > 5 ? 4 : 7;
  await slider.evaluate((input, value) => {
    input.value = String(value);
    input.dispatchEvent(new Event('input', {bubbles: true}));
  }, changed);
  assert.equal(Number(await slider.inputValue()), changed);
  return {initial, changed};
}
try{
 for(const width of [390,1280]){
  await menu('Open rates');await p.setViewportSize({width,height:width===390?844:900});
  await p.getByRole('button',{name:/^Open activity\.rates\.group\./}).click();
  await p.locator('[data-guide-item="rate:pair-received"]').click();
  const badge = p.locator('app-single-card button.activities-rate-score-badge.is-pending:visible').first();
  await badge.waitFor();
  assert.match(await badge.innerText(), /Rate\s+\d/);
  await badge.click();
  const list = await checkEditor(p.locator('.app-menu__panel app-menu-rate:visible').last());
  await p.keyboard.press('Escape');
  await p.getByRole('button',{name:'Open rates fullscreen mode',exact:true}).click();
  const card=p.locator('.smart-list__fullscreen-card--active');
  await card.locator('app-single-card .activities-rate-score-badge.is-pending').waitFor();
  assert.equal(await card.locator('app-pair-card').count(),0);
  const fullscreen = await checkEditor(p.locator('app-activities-popup app-menu-rate:visible').first());
  await p.getByRole('button',{name:'Exit rates fullscreen mode',exact:true}).click();
  checks.push({width,bucket:'pair-received',list,fullscreen,ratingSubmitted:false});
 }
 assert.deepEqual(errors,[]);console.log(JSON.stringify({status:'PASS',checks}));
}finally{fs.writeFileSync(`${out}/rating-arrow-checks.json`,JSON.stringify({checks,errors},null,2)+'\n');await browser.close();}
