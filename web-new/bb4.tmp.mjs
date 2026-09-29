import { PNG } from "pngjs"; import fs from "fs";
const [,, id,y0,y1]=process.argv;
for (const n of ["actual","reference"]) {
const a=PNG.sync.read(fs.readFileSync(`.visual/out/code-input/${id}.${n}.png`));
let minx=999,maxx=-1,miny=999,maxy=-1;
for(let y=+y0;y<=+y1;y++)for(let x=8;x<300;x++){const i=(y*a.width+x)*4;if(a.data[i]<120){minx=Math.min(minx,x);maxx=Math.max(maxx,x);miny=Math.min(miny,y);maxy=Math.max(maxy,y)}}
console.log(n,minx,maxx,miny,maxy)}
