// The opening scene: one sentence, a team, one question back. Same vocabulary as the Network view.

import * as T from './assets/vendor/three-scene.min.js';
const {EffectComposer,RenderPass,UnrealBloomPass,OutputPass}=T;
const Q=new URLSearchParams(location.search),FIX=Q.has('t')?+Q.get('t'):null,ph=innerWidth<=900,$=i=>document.getElementById(i),hero=$('hero');let SW=hero.clientWidth,SH=hero.clientHeight,LG=document.documentElement.lang==='fr'?1:0;
const r=new T.WebGLRenderer({canvas:$('c'),antialias:true});r.setPixelRatio(Math.min(devicePixelRatio,2));r.setSize(SW,SH,false);r.toneMapping=T.NoToneMapping;
const s=new T.Scene();s.background=new T.Color(0x08090b);const A=T.AdditiveBlending;
const env=new T.Scene();for(const [x,y,z,w,h,k] of [[-6,9,4,4,6,9],[8,4,-4,1.4,8,7],[0,11,-3,9,2,4],[5,2,9,2,5,2]]){const m=new T.Mesh(new T.PlaneGeometry(w,h),new T.MeshBasicMaterial({color:new T.Color(1,1,1).multiplyScalar(k),side:2}));m.position.set(x,y,z);m.lookAt(0,0,0);env.add(m)}s.environment=new T.PMREMGenerator(r).fromScene(env,.03).texture;
const cnv=(n,f)=>{const c=document.createElement('canvas');c.width=c.height=n;f(c.getContext('2d'),n/2,n);const t=new T.CanvasTexture(c);t.colorSpace=T.SRGBColorSpace;t.anisotropy=8;return t};
const rgba=(h,a)=>{const c=new T.Color(h);c.convertLinearToSRGB();const k=new T.Color(h).getStyle().match(/\d+/g);return`rgba(${k[0]},${k[1]},${k[2]},${a})`};
const glow=cnv(256,(g,m)=>{const q=g.createRadialGradient(m,m,0,m,m,m);q.addColorStop(0,'rgba(255,255,255,1)');q.addColorStop(.25,'rgba(255,255,255,.42)');q.addColorStop(.6,'rgba(255,255,255,.1)');q.addColorStop(1,'rgba(255,255,255,0)');g.fillStyle=q;g.fillRect(0,0,256,256)});
const V=(x,y,z)=>new T.Vector3(x,y,z),cl=(x,a=0,b=1)=>Math.min(b,Math.max(a,x)),ez=x=>1-Math.pow(1-cl(x),3),io=x=>{x=cl(x);return x<.5?4*x*x*x:1-Math.pow(-2*x+2,3)/2};
// projects: the discs of the Network view, in its own colours
const P={shop:{c:'#79afff',x:.3,z:2.3,r:2.5,n:['SHOP','BOUTIQUE']},pay:{c:'#fc8c45',x:-4.2,z:-1.6,r:2.05,n:['PAYMENT','PAIEMENT']},mock:{c:'#c194ff',x:4.5,z:-1.2,r:2.15,n:['MOCKUPS','MAQUETTES']},acct:{c:'#fa7fb3',x:.35,z:-4.6,r:1.75,n:['ACCOUNTS','COMPTES']}};
for(const k in P){const p=P[k];const t=cnv(512,(g,m)=>{const q=g.createRadialGradient(m,m,0,m,m,m);q.addColorStop(0,rgba(p.c,.05));q.addColorStop(.6,rgba(p.c,.15));q.addColorStop(.965,rgba(p.c,.36));q.addColorStop(.97,rgba(p.c,0));g.fillStyle=q;g.fillRect(0,0,512,512);g.lineWidth=5;g.strokeStyle=rgba(p.c,1);g.beginPath();g.arc(m,m,m*.968,0,7);g.stroke();g.lineWidth=1.6;g.strokeStyle='rgba(255,255,255,.75)';g.beginPath();g.arc(m,m,m*.968,0,7);g.stroke()});
  const m=new T.Mesh(new T.PlaneGeometry(p.r*2,p.r*2),new T.MeshBasicMaterial({map:t,transparent:true,depthWrite:false}));m.rotation.x=-Math.PI/2;m.position.set(p.x,0,p.z);s.add(m);p.m=m;
  const e=document.createElement('div');e.className='disc';e.style.color=p.c;e.style.borderColor=p.c+'99';$('labs').append(e);p.e=e}
for(const R of [8.2,11.4]){const g=new T.BufferGeometry().setFromPoints(new T.EllipseCurve(0,0,R,R).getPoints(240).map(q=>V(q.x,-.02,q.y)));const l=new T.Line(g,new T.LineDashedMaterial({color:0x6f6a80,dashSize:.16,gapSize:.2,transparent:true,opacity:.5}));l.computeLineDistances();s.add(l)}
// sessions: a column that rises as the context fills
const signs={claude(g,m){g.lineWidth=13;for(let i=0;i<4;i++){const a=i*Math.PI/4;g.beginPath();g.moveTo(m-40*Math.cos(a),m-40*Math.sin(a));g.lineTo(m+40*Math.cos(a),m+40*Math.sin(a));g.stroke()}},gemini(g,m){g.beginPath();g.moveTo(m,m-46);g.quadraticCurveTo(m+6,m-6,m+46,m);g.quadraticCurveTo(m+6,m+6,m,m+46);g.quadraticCurveTo(m-6,m+6,m-46,m);g.quadraticCurveTo(m-6,m-6,m,m-46);g.fill()},z(g,m){g.lineWidth=14;g.beginPath();g.moveTo(m-26,m-26);g.lineTo(m+26,m-26);g.lineTo(m-26,m+26);g.lineTo(m+26,m+26);g.stroke()},codex(g,m){g.lineWidth=13;g.beginPath();g.moveTo(m-32,m-24);g.lineTo(m-8,m);g.lineTo(m-32,m+24);g.moveTo(m+4,m+26);g.lineTo(m+34,m+26);g.stroke()},cursor(g,m){g.lineWidth=11;g.beginPath();for(const i of[0,2,4]){const a=-Math.PI/2+i*Math.PI/3;g.moveTo(m,m);g.lineTo(m+46*Math.cos(a),m+46*Math.sin(a))}g.stroke()}};
const C=[{k:'shop',dx:-.75,dz:-.2,h:1.5,h2:2.3,tool:'claude',l:['Project Lead','Chef de projet'],at:3.5,hot:1},{k:'shop',dx:1.15,dz:.35,h:.8,h2:1.6,tool:'cursor',l:['Developer','Développeuse'],d:['cart','panier'],at:5.2,hot:1},{k:'pay',dx:.2,dz:.2,h:1.1,h2:2.9,tool:'codex',l:['Developer','Développeur'],d:['payment','paiement'],at:4.6,hot:1},{k:'mock',dx:-.3,dz:.1,h:1.0,h2:1.9,tool:'gemini',l:['Designer','Designer'],at:5.8,hot:1},
 {k:'acct',dx:-.5,dz:0,h:1.1,h2:1.1,tool:'z',at:-1},{k:'acct',dx:.6,dz:.2,h:.6,h2:.6,tool:'claude',at:-1},{k:'mock',dx:1.15,dz:-.5,h:.5,h2:.5,tool:'z',at:-1}];
for(const o of C){const p=P[o.k],col=new T.Color(p.c);o.x=p.x+o.dx;o.z=p.z+o.dz;o.g=new T.Group();o.g.position.set(o.x,0,o.z);s.add(o.g);const hot=o.hot;
  const geo=new T.CylinderGeometry(.2,.2,1,6,1,true).translate(0,.5,0);o.sh=new T.Mesh(geo,new T.MeshBasicMaterial({color:col,transparent:true,opacity:hot?.3:.1,blending:A,side:2,depthWrite:false}));o.ed=new T.LineSegments(new T.EdgesGeometry(new T.CylinderGeometry(.2,.2,1,6).translate(0,.5,0)),new T.LineBasicMaterial({color:col.clone().lerp(new T.Color(1,1,1),.35),transparent:true,opacity:hot?.9:.5}));
  o.co=new T.Mesh(new T.CylinderGeometry(.055,.085,1,12,1,true).translate(0,.5,0),new T.MeshBasicMaterial({color:new T.Color(1,1,1).lerp(col,.25).multiplyScalar(hot?1.05:.15),transparent:true,blending:A,depthWrite:false}));o.b=new T.Group();o.b.add(o.sh,o.ed,o.co);o.g.add(o.b);
  o.ha=new T.Sprite(new T.SpriteMaterial({map:glow,color:col,transparent:true,opacity:hot?.95:.12,blending:A,depthWrite:false}));o.ha.scale.setScalar(hot?2.0:1.1);o.g.add(o.ha);
  o.ic=new T.Sprite(new T.SpriteMaterial({map:cnv(192,(g,m)=>{g.beginPath();for(let i=0;i<6;i++){const a=-Math.PI/2+i*Math.PI/3;g.lineTo(m+76*Math.cos(a),m+76*Math.sin(a))}g.closePath();g.fillStyle='#0b0d12';g.fill();g.lineWidth=7;g.strokeStyle=p.c;g.stroke();g.strokeStyle=g.fillStyle='#fff';g.lineCap=g.lineJoin='round';signs[o.tool](g,m)}),transparent:true,depthTest:false}));o.ic.scale.setScalar(.78);o.ic.renderOrder=5;o.g.add(o.ic);
  o.w=[0,1,2].map(()=>{const m=new T.Mesh(new T.RingGeometry(.95,1,72),new T.MeshBasicMaterial({color:0xffffff,transparent:true,opacity:0,side:2,depthWrite:false}));m.rotation.x=-Math.PI/2;m.position.y=.02;o.g.add(m);return m});
  if(o.l){o.e=document.createElement('div');o.e.className='lab';$('labs').append(o.e)}}
// the human
const gold=new T.MeshPhysicalMaterial({color:0xf0c478,metalness:1,roughness:.2,envMapIntensity:3.4});const ME=V(.2,ph?4.6:5.2,-1.2);
const me=new T.Mesh(new T.SphereGeometry(.5,64,48),gold);me.position.copy(ME);s.add(me);const ring=new T.Mesh(new T.TorusGeometry(.86,.035,24,140),gold);ring.position.copy(ME);ring.rotation.set(Math.PI/2-.25,.22,0);s.add(ring);
const mh=new T.Sprite(new T.SpriteMaterial({map:glow,color:0xf0d9a8,transparent:true,opacity:.13,blending:A,depthWrite:false}));mh.scale.setScalar(3.4);mh.position.copy(ME);s.add(mh);
const strand=(col,rad)=>{const m=new T.Mesh(new T.BufferGeometry(),new T.MeshBasicMaterial({color:new T.Color(col),transparent:true}));m.frustumCulled=false;m.rad=rad;s.add(m);return m};
// The tube is rebuilt only when one of its ends has moved.
const lay=(m,cu,u,op)=>{const k=cu.v0.y.toFixed(2)+cu.v2.y.toFixed(2);if(m.k!==k){m.k=k;m.geometry.dispose();m.geometry=new T.TubeGeometry(cu,64,m.rad,6)}m.geometry.setDrawRange(0,Math.floor(u*64)*36);m.material.opacity=op;m.visible=u>.01};
const dia=()=>{const g=new T.Mesh(new T.OctahedronGeometry(.17),new T.MeshBasicMaterial({color:new T.Color('#b9b4ff').multiplyScalar(1.3),transparent:true,opacity:0}));g.scale.set(.75,1.25,.75);s.add(g);return g};
const L=[[0,2,4.0],[0,1,4.7],[0,3,5.2],[2,3,7.4],[1,3,8.2],[4,5,-1]].map(([a,b,at])=>({a:C[a],b:C[b],at,t:strand(at<0?'#5d5a66':'#dcd9ea',at<0?.014:.024),d:dia(),p:[0,1].map(()=>{const q=new T.Sprite(new T.SpriteMaterial({map:glow,color:new T.Color(1,1,1).multiplyScalar(1.4),transparent:true,opacity:0,blending:A,depthWrite:false}));q.scale.setScalar(.5);s.add(q);return q})}));
const gp=new T.Sprite(new T.SpriteMaterial({map:glow,color:new T.Color('#ffd88a').multiplyScalar(2),transparent:true,opacity:0,blending:A,depthWrite:false}));gp.scale.setScalar(1.1);s.add(gp);const gr=new T.Mesh(new T.RingGeometry(.97,1,100),new T.MeshBasicMaterial({color:0xffdf9c,transparent:true,opacity:0,side:2,blending:A,depthWrite:false}));gr.rotation.x=-Math.PI/2;s.add(gr);
const gl=strand('#d9ad5f',.022);
const cam=new T.PerspectiveCamera(30,1,.1,90);const comp=new EffectComposer(r,new T.WebGLRenderTarget(SW*r.getPixelRatio(),SH*r.getPixelRatio(),{type:T.HalfFloatType,samples:4}));comp.addPass(new RenderPass(s,cam));const bloom=new UnrealBloomPass(new T.Vector2(SW,SH),.2,.4,1.02);comp.addPass(bloom);comp.addPass(new OutputPass());
const SAY=['“Set up a team for the shop: a project lead, two developers, a designer.”','« Monte-moi une équipe pour la boutique : un chef de projet, deux développeurs, une designer. »'];let wi=[];
function words(l){LG=l;$('say').innerHTML=SAY[l].split(' ').map(w=>`<i>${w} </i>`).join('');wi=[...$('say').children];for(const k in P)P[k].e.textContent=P[k].n[l];for(const o of C)if(o.e){o.nw=null;o.e.innerHTML=o.l[l]+(o.d?`<s>${o.d[l]}</s>`:'')}}words(LG);addEventListener('lang',e=>words(e.detail));
const v=new T.Vector3(),scr=p=>{v.copy(p).project(cam);return[(v.x*.5+.5)*SW,(-v.y*.5+.5)*SH]},put=(e,x,y,tr='-50%,-50%')=>e.style.transform=`translate(${x}px,${y}px) translate(${tr})`;
const LOOP=18.5;
function frame(t){
  const out=cl((LOOP-t)/.8),sw=Math.sin(t*.17)*.07;cam.aspect=SW/SH;const dist=ph?43:21.6,el=.47;cam.position.set(Math.sin(sw)*dist,Math.sin(el)*dist,Math.cos(sw)*Math.cos(el)*dist);cam.lookAt(0,1.55,-.6);const w=SW,h=SH;if(ph)cam.setViewOffset(w,h,0,-h*.235,w,h);else cam.setViewOffset(w,h,-w*.212,-h*.004,w,h);cam.updateProjectionMatrix();cam.updateMatrixWorld();
  wi.forEach((e,i)=>e.classList.toggle('on',t>.5+i*.15));{const [x,y]=scr(ME.clone().add(V(1.15,.25,0)));$('say').style.opacity=cl(t*2)*cl((9.7-t)/.5);put($('say'),x,y,'0,-50%')}
  const talk=t>.4&&t<3;me.scale.setScalar(1+(talk?.04*Math.sin(t*16)*Math.sin(t*5):0));ring.rotation.z=t*.4;
  for(const o of C){const hot=o.hot,u=ez((t-o.at)/.9)*(hot?out:1);let hh=o.h+(o.h2-o.h)*cl((t-o.at)/9);
    let flash=0;if(o===C[2]){const q=t-13.6;if(q>0){flash=Math.max(0,1-Math.abs(q-.5)*2);hh=q<.5?o.h2:.75+q*.06}} // a full session hands over to a fresh one
    o.H=Math.max(.001,hh*u);o.b.scale.set(1,o.H,1);o.b.visible=o.ic.visible=u>.01;o.ha.material.opacity=(hot?.55+.1*Math.sin(t*2.4+o.x):.1)*u+flash;o.ha.position.y=o.ic.position.y=o.H+.2;o.ic.scale.setScalar(.78*u+flash*.3);
    o.w.forEach((m,i)=>{const q=(t*.5+i/3+o.x)%1;m.scale.setScalar(.28+q*.62);m.material.opacity=u*(hot?.75:.28)*(1-q)});
    if(o.e){const [x,y]=scr(V(o.x,o.H+.2,o.z));const right=o===C[1]||o===C[3];if(o.lw!==SW+(o.nw?.1:0)+LG){o.lw=SW+(o.nw?.1:0)+LG;o.wd=o.e.offsetWidth}o.e.style.opacity=cl((t-o.at-.6)*2)*out;put(o.e,ph?Math.min(SW-6-o.wd/2,Math.max(6+o.wd/2,x)):right?Math.min(x+26,SW-8-o.wd):x-26,y-(ph?20:0),ph?'-50%,-100%':right?'0,-50%':'-100%,-50%');if(o===C[2]){const nw=t>14.1&&t<17;if(o.nw!==nw){o.nw=nw;o.e.innerHTML=o.l[LG]+`<s>${nw?['fresh session','session neuve'][LG]:o.d[LG]}</s>`}}}}
  for(const l of L){const u=io((t-l.at)/.8)*(l.at>0?out:1),a=V(l.a.x,l.a.H+.2,l.a.z),b=V(l.b.x,l.b.H+.2,l.b.z),m=a.clone().add(b).multiplyScalar(.5);m.y=Math.max(a.y,b.y)+.5+a.distanceTo(b)*.33;const cu=new T.QuadraticBezierCurve3(a,m,b);const dim=l.at<0;lay(l.t,cu,u,dim?.55*u:.92*u);l.d.position.copy(cu.getPoint(.5));l.d.rotation.y=t;l.d.material.opacity=dim?.45:cl(u*2-1);l.p.forEach((q,i)=>{const z=((t-l.at)*.34+i*.5)%1;q.position.copy(cu.getPoint(i?1-z:z));q.material.opacity=!dim&&u>=1?Math.sin(z*Math.PI)*.95:0})}
  // gold: the sentence goes down, one question comes up, the answer goes down
  const a=ME.clone(),b=V(C[0].x,Math.max(.1,C[0].H||0)+.2,C[0].z),m=a.clone().add(b).multiplyScalar(.5).add(V(-1.5,.9,.8));const cu=new T.QuadraticBezierCurve3(a,m,b);lay(gl,cu,io((t-2.5)/.9),.95*out);
  let q=-1;if(t>2.5&&t<3.4)q=io((t-2.5)/.9);else if(t>9.2&&t<10.1)q=1-io((t-9.2)/.9);else if(t>12.5&&t<13.4)q=io((t-12.5)/.9);gp.material.opacity=q>=0?1:0;if(q>=0)gp.position.copy(cu.getPoint(q));
  const z=t>3.4&&t<4.8?(t-3.4)/1.4:t>13.4&&t<14.8?(t-13.4)/1.4:-1;gr.material.opacity=z>=0?.9*(1-z):0;gr.position.set(C[0].x,.04,C[0].z);gr.scale.setScalar(.3+z*4.4);
  const cd=cl((t-10)/.5)*cl((13.6-t)/.5);$('card').style.opacity=cd;$('card').style.transform=`translateY(${(1-ez(cd))*18}px)`;$('o1').classList.toggle('ok',t>11.9);
  for(const k in P){const p=P[k],[x,y]=scr(V(p.x,0,p.z+p.r*.97));put(p.e,x,y)}
  comp.render()}
window.__frame=frame;addEventListener('resize',()=>{SW=hero.clientWidth;SH=hero.clientHeight;r.setSize(SW,SH,false);comp.setSize(SW,SH)});
// Runs only while the hero is on screen; if frames are slow, first a lighter picture, then a still one.
let run=false,on=true,loop=false,ck=0,last=0,light=false,asked=false,sum=0,dts=[];
function go(n){if(!run||!on||document.hidden){loop=false;return}const d=n-last;last=n;ck+=Math.min(100,Math.max(0,d))/1000;frame(ck%LOOP);
  if(d>0&&d<3000&&ck>1){dts.push(d);sum+=d}if(dts.length>=50||sum>3000){const m=dts.sort((a,b)=>a-b)[dts.length>>1];dts=[];sum=0;if(!light&&m>40){light=true;bloom.enabled=false;r.setPixelRatio(1);comp.setPixelRatio(1)}else if(light&&!asked&&m>70){run=false;loop=false;dispatchEvent(new Event('slow'));return}}
  requestAnimationFrame(go)}
function kick(){if(run&&on&&!loop&&!document.hidden){loop=true;last=performance.now();dts=[];requestAnimationFrame(go)}}
new IntersectionObserver(e=>{on=e[0].isIntersecting;kick()}).observe(hero);addEventListener('visibilitychange',kick,true);
// `byHand`: someone pressed the button, so the scene is never taken away from them.
export function play(byHand){asked=!!byHand;if(FIX!==null){document.fonts.ready.then(()=>{frame(FIX);frame(FIX)});return}run=true;kick()}
export function hold(){run=false}
