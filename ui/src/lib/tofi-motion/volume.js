import * as T from 'three'

// Inflate the exact avatar path like a membrane pinned along its outline.
// Solve -Δp = 4 inside it. For a circle, p = R² - r², so ±√p makes a sphere.
export function inflate(shape) {
  const path=new Path2D(shape.body)
  const test=document.createElement('canvas').getContext('2d')
  const step=2.5, n=320/step+1
  const inside=new Uint8Array(n*n), pressure=new Float32Array(n*n)
  const nodes=[]
  const X=i=>i%n*step, Y=i=>Math.floor(i/n)*step
  for(let i=0;i<n*n;i++) if(test.isPointInPath(path,X(i),Y(i))){
    inside[i]=1
    nodes.push(i)
  }
  // Fractional distances at boundary cells prevent steps at shallow angles.
  const boundary=new Map()
  function crossing(i,j){
    const key=i*n*n+j
    if(!boundary.has(key)){
      let a=0,b=1
      for(let k=0;k<10;k++){
        const u=(a+b)/2
        if(test.isPointInPath(path,X(i)+(X(j)-X(i))*u,Y(i)+(Y(j)-Y(i))*u)) a=u
        else b=u
      }
      boundary.set(key,Math.max(.001,(a+b)/2))
    }
    return boundary.get(key)
  }
  const diag=new Float32Array(n*n)
  for(const i of nodes){
    for(const j of [i-1,i+1,i-n,i+n]) diag[i]+=inside[j]?1:1/crossing(i,j)
  }
  for(let k=0;k<136;k++){
    for(const i of nodes){
      const p=(4*step*step+pressure[i-1]+pressure[i+1]+pressure[i-n]+pressure[i+n])/diag[i]
      pressure[i]+=1.79*(p-pressure[i])
    }
  }
  const xyz=[],uv=[],triangles=[],cache=new Map()
  function vertex(i,j){
    const key=i*n*n+j
    if(cache.has(key)) return cache.get(key)
    const t=i===j ? 0 : crossing(i,j)
    const x=X(i)+(X(j)-X(i))*t, y=Y(i)+(Y(j)-Y(i))*t
    const h=i===j ? Math.sqrt(Math.max(0,pressure[i]))*.81 : 0
    const index=xyz.length/3
    xyz.push(x-160,160-y,h,x-160,160-y,-h)
    // Each hemisphere has its own texture space so only the front has eyes.
    uv.push(x/640,1-y/320,.5+x/640,1-y/320)
    cache.set(key,index)
    return index
  }
  function cell(a,b,c){
    const ring=[]
    for(const [i,j] of [[a,b],[b,c],[c,a]]){
      if(inside[i]) ring.push(vertex(i,i))
      if(inside[i]!==inside[j]) ring.push(inside[i]?vertex(i,j):vertex(j,i))
    }
    for(let k=2;k<ring.length;k++){
      const [i,j,l]=[ring[0],ring[k-1],ring[k]]
      triangles.push(i,j,l,i+1,l+1,j+1)
    }
  }
  for(let i=0;i<n*(n-1);i++){
    if(i%n===n-1) continue
    cell(i,i+n,i+1)
    cell(i+n,i+n+1,i+1)
  }
  const geo=new T.BufferGeometry()
  geo.setAttribute('position',new T.Float32BufferAttribute(xyz,3))
  geo.setAttribute('uv',new T.Float32BufferAttribute(uv,2))
  geo.setIndex(triangles)
  geo.computeVertexNormals()
  const norm=geo.attributes.normal
  // Join normals at the UV seam, then smooth across neighbouring faces.
  const links=Array.from({length:norm.count},()=>new Set())
  for(let i=0;i<triangles.length;i+=3){
    const [a,b,c]=triangles.slice(i,i+3)
    for(const [j,k] of [[a,b],[b,c],[c,a]]) {links[j].add(k);links[k].add(j)}
  }
  for(let k=0;k<5;k++){
    for(let i=0;i<norm.count;i+=2){
      if(xyz[i*3+2]===0){
        norm.setZ(i,0)
        norm.setZ(i+1,0)
      }
    }
    const smooth=new Float32Array(norm.array.length)
    for(let i=0;i<norm.count;i++){
      let x=norm.getX(i)*2,y=norm.getY(i)*2,z=norm.getZ(i)*2
      for(const j of links[i]){x+=norm.getX(j);y+=norm.getY(j);z+=norm.getZ(j)}
      const d=Math.hypot(x,y,z)||1
      smooth.set([x/d,y/d,z/d],i*3)
    }
    norm.array.set(smooth)
  }
  for(let i=0;i<norm.count;i+=2) if(xyz[i*3+2]===0){
    const d=Math.hypot(norm.getX(i),norm.getY(i))||1
    for(const j of [i,i+1]) norm.setXYZ(j,norm.getX(j)/d,norm.getY(j)/d,0)
  }
  return geo
}
