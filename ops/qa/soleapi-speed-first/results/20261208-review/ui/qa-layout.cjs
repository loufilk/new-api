const fs = require('node:fs');
const path = require('node:path');
const assert = require('node:assert/strict');
const { spawn } = require('node:child_process');
const { chromium } = require('/opt/codex/runtimes/codex-primary-runtime/dependencies/node/node_modules/playwright');
const base = __dirname;
const origin = 'http://127.0.0.1:44173';
const records = [];
const errors = [];
let browser, server;
(async () => {
 try {
  try { await fetch(origin+'/__qa/state'); } catch {
   server=spawn('python3',[path.join(base,'qa-server.py')],{stdio:'ignore'});
   for(let n=0;n<30;n++){try{await fetch(origin+'/__qa/state');break;}catch{await new Promise(resolve=>setTimeout(resolve,100));}}
  }
  browser=await chromium.launch({executablePath:'/workspace/scratch/c59f0c8a99ab/runtime/browser-deps/usr/lib/chromium/chromium-headless-shell',headless:true,args:['--no-sandbox']});
  for(const config of [
   {width:1440,height:1000,mobile:false,name:'desktop-overview-zh',columns:2},
   {width:1920,height:1080,mobile:false,name:'wide-desktop-overview-zh',columns:4},
   {width:390,height:844,mobile:true,name:'mobile-overview-zh',columns:1},
   {width:320,height:720,mobile:true,name:'small-mobile-overview-zh',columns:1},
  ]) {
   const context=await browser.newContext({viewport:{width:config.width,height:config.height},isMobile:config.mobile,hasTouch:config.mobile,deviceScaleFactor:1,locale:'zh-CN',timezoneId:'Asia/Shanghai',reducedMotion:'reduce'});
   await context.route('**/*',route=>{
    const url=new URL(route.request().url());
    if(['127.0.0.1','localhost'].includes(url.hostname))return route.continue();
    if(url.hostname==='api.github.com'&&url.pathname==='/repos/QuantumNous/new-api/releases')return route.fulfill({status:200,contentType:'application/json',body:'[]'});
    return route.abort();
   });
   const page=await context.newPage();
   page.on('pageerror',error=>errors.push(String(error)));
   await page.goto(origin+'/system-settings/billing/speed',{waitUntil:'networkidle',timeout:30000});
   await page.getByText('本节点账务',{exact:true}).waitFor();
   const layout=await page.getByText('共享队列长度',{exact:true}).evaluate(element=>{
    const row=element.closest('.group').parentElement;
    return {timezone:Intl.DateTimeFormat().resolvedOptions().timeZone,localTime:new Date().toString(),viewport:innerWidth,pageWidth:document.documentElement.scrollWidth,cards:[...row.children].map(card=>({bounds:card.getBoundingClientRect().toJSON(),paragraphs:[...card.querySelectorAll('p')].map(p=>({text:p.textContent,clientWidth:p.clientWidth,scrollWidth:p.scrollWidth,bounds:p.getBoundingClientRect().toJSON()}))}))};
   });
   assert.equal(layout.timezone,'Asia/Shanghai');
   assert.ok(layout.pageWidth<=config.width+1);
   const firstRowCount=layout.cards.filter(card=>card.bounds.y===layout.cards[0].bounds.y).length;
   assert.equal(firstRowCount,config.columns);
   for(const card of layout.cards)for(const paragraph of card.paragraphs)assert.ok(paragraph.scrollWidth<=paragraph.clientWidth+1);
   await page.screenshot({path:path.join(base,config.name+'.png'),fullPage:true});
   if(config.width===1440){
    fs.copyFileSync(path.join(base,config.name+'.png'),path.join(base,'smoke-desktop.png'));
    fs.writeFileSync(path.join(base,'metric-layout-after.json'),JSON.stringify(layout,null,2)+'\n');
    await page.getByRole('table',{name:'失败计费事件'}).scrollIntoViewIfNeeded();
    await page.screenshot({path:path.join(base,'desktop-configuration-deadletters-zh.png'),fullPage:true});
   }
   records.push({viewport:`${config.width}x${config.height}`,columns:firstRowCount,layout});
   console.log('PASS '+config.name+' columns='+firstRowCount+' pageWidth='+layout.pageWidth);
   await context.close();
  }
  assert.deepEqual(errors,[]);
  fs.writeFileSync(path.join(base,'layout-report.json'),JSON.stringify({browserVersion:await browser.version(),api_mode:'synthetic',timezone:'Asia/Shanghai',source_patch:'metrics.tsx: xl:grid-cols-4 -> 2xl:grid-cols-4',records,errors},null,2)+'\n');
 }catch(error){console.error(error);process.exitCode=1;}
 finally {if(browser)await browser.close();if(server)server.kill();}
})();
