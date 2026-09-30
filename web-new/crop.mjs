import fs from "node:fs"; import { PNG } from "pngjs";
const [,, stem, x,y,w,h,scale, out] = process.argv;
const X=+x,Y=+y,W=+w,H=+h,S=+scale;
const load=f=>PNG.sync.read(fs.readFileSync(f));
const imgs=[load(stem+".actual.png"),load(stem+".reference.png")];
const o=new PNG({width:W*S,height:(H*S+6)*2});
o.data.fill(255);
imgs.forEach((im,k)=>{for(let j=0;j<H*S;j++)for(let i=0;i<W*S;i++){const sx=X+Math.floor(i/S),sy=Y+Math.floor(j/S);const si=(sy*im.width+sx)*4;const di=((k*(H*S+6)+j)*W*S+i)*4;for(let c=0;c<4;c++)o.data[di+c]=im.data[si+c];}});
fs.writeFileSync(out,PNG.sync.write(o));
