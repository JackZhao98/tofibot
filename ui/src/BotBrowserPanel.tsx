import "./desktop-presence.css";
import "./desktop-screen.css";
import { useEffect, useState } from 'react';
import { useTranslation } from './i18n';
import { ScreenPanel } from './ds/ScreenPanel/ScreenPanel';
import { BotBrowserVideo } from './BotBrowserVideo';
import { browserStatusKey, canShowBrowserFrame, type BrowserSource } from './botBrowserSource';
import { StopTaskButton } from './StopTaskButton';
import type { Run } from './types';

/** The web view of a Mac browser is observation only: no input listeners or desktop controls. The Mac app shows its own browser in a native side panel instead. */
export function BotBrowserPanel({source, expanded, folded = false, onClose, onExpand, members = [], onStopped, onStopError}: {source: BrowserSource; expanded: boolean; folded?: boolean; onClose: () => void; onExpand: () => void; /** Bot names, to say which Bot is using the browser. */ members?: Array<{id: string; name: string}>; onStopped?: (run: Run) => void; onStopError?: (message: string) => void}) {
  const {t} = useTranslation('computer');
  const [live, setLive] = useState(source);
  const [visible, setVisible] = useState(!document.hidden);
  useEffect(() => { setLive(source); }, [source]);
  useEffect(() => {
    const sync = () => setVisible(!document.hidden);
    document.addEventListener('visibilitychange', sync);
    return () => document.removeEventListener('visibilitychange', sync);
  }, []);
  const key = browserStatusKey(live);
  const statusKey = `browser.status.${key}` as 'browser.status.idle';
  // Who is using the Mac browser and on which site, in the chin beside the
  // status: the Bot's name while it works, the current page's host (never the
  // full URL), and the stop entry for that Bot's current task.
  const activity = live.activity;
  const botName = activity ? members.find(member => member.id === activity.bot_id)?.name : undefined;
  const status = key === 'working' && botName ? t('desktop.status.bot', {name: botName}) : t(statusKey);
  return <section className={`computer-detail bot-browser-panel${expanded ? " is-expanded" : ""}`} data-browser-source={source.computer_id}>
    <ScreenPanel size={expanded ? "large" : "small"} source={t('browser.source')} expanded={expanded} onExpand={onExpand} expandLabel={t(expanded ? 'browser.shrink' : 'browser.enlarge')}
      onClose={onClose} closeLabel={t('browser.close')} screenClassName="bot-browser-screen" screenProps={{"data-desktop-frame": "", onClick: expanded ? undefined : onExpand}}
      chin={<>
        <span className="bot-browser-chin-text" role="status">{status}</span>
        {live.host && <bdi className="bot-browser-host" dir="ltr" title={live.host}>{live.host}</bdi>}
        {activity && <StopTaskButton runId={activity.run_id} name={botName} onStopped={onStopped} onError={onStopError} />}
      </>}>
      <BotBrowserVideo source={live} visible={visible && !folded} onStatus={setLive}/>
      {!canShowBrowserFrame(live) && <p className="bot-browser-state" role="status">{t(statusKey)}</p>}
      {!expanded && <button type="button" className="desktop-enlarge" aria-label={t('browser.enlarge')} onClick={event => {event.stopPropagation(); onExpand();}}/>}
    </ScreenPanel>
  </section>;
}
