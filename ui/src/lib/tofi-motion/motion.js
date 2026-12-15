import {performances} from '../tofi-avatar/performances.js'
const {sin,cos,PI,exp}=Math
const bump=(x,width)=>exp(-((x/width)**2))
export const durations={work:4.8,look:4.2,done:2.4,nap:5.2}

export function motion(shape,action,t,flat){
  const {face,life}=performances[shape]
  const a=2*PI*t
  const pulse=(at,w)=>bump(t-at,w)
  const rest=action==='nap'
  const focus=action==='work'
  const check=action==='look'
  const done=action==='done'
  const glance=focus ? pulse(.756,.128) : 0
  const blink=rest?1:Math.max(pulse(.28,.018),pulse(.61,.018))
  const breath=1-cos(2*a)
  const drift=check ? sin(a)*.9 : focus ? .64*sin(3*a)+.23*sin(6*a) : 0
  const ear=pulse(.14,.031)+.72*pulse(.212,.024)
  const peek=check?pulse(.32,.17)-pulse(.72,.143):0
  const spring=done ? pulse(.25,.093)+.58*pulse(.545,.074) : 0
  const land=done ? pulse(.094,.04)+pulse(.407,.049)+.51*pulse(.67,.049) : 0
  const beat=focus?(1-glance)*(.5-.5*cos(8*a)):0
  // In the flat view the face leads a glance, with a small delayed lean.
  const turn=flat ? 0 : drift*.114+(peek*.32+glance*.25)*face
  const lean=flat ? (pulse(.8,.102)*Number(focus)-peek)*face : 0
  return {
    phase:a, x:drift*4+3*peek+lean*3, y:beat*5-6*glance-3*spring,
    r:glance*-6*face+peek*6+(focus?sin(4*a)*1.6:0),
    b:breath*(rest?life.sleepBreath[0]:life.breath[0]),s:2*glance+spring,
    e:ear*life.twitch*1.4+glance*1.25,t:sin(2*a)*life.sway*1.4,
    k:rest?1:0,pl:0,pr:0,ps:0,
    g:drift, o:1-blink,lid:rest?0:blink,joy:done?(pulse(.29,.2)+pulse(.6,.15)):0,
    stretch:1+spring*.048-land*.096-.025*beat+breath*(rest ? .013 : .004),
    pitch:flat ? 0 : (focus ? .084*beat-.12*glance : sin(a)*.025),turn,
    tilt:lean*.038+peek*-.065+spring*.097*face+(focus ? .015*sin(4*a) : 0),jump:24*spring
  }
}
