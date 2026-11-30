import { ref } from 'vue';
import completionSound from './assets/win98-notify.mp3';

const soundKey = 'dpich.tray.completion-sounds';

export const createCompletionSound = () => {
  const AudioContext = window.AudioContext ?? window.webkitAudioContext;
  let audio;
  let clip;
  let playing;
  const enabled = ref(false);
  let disposed = false;
  let preferenceRevision = 0;
  const lifetime = new AbortController();
  try {
    enabled.value = localStorage.getItem(soundKey) === 'true';
  } catch {
    enabled.value = false;
  }

  const unlockSound = async () => {
    if (disposed || !enabled.value || !AudioContext || (audio?.state === 'running' && clip)) return;
    try {
      audio ??= new AudioContext();
      const resume = audio.state !== 'running' ? audio.resume() : undefined;
      clip ??= fetch(completionSound, { signal: lifetime.signal }).then(async (response) => {
        if (!response.ok) throw new Error('Could not load the completion sound.');
        return audio.decodeAudioData(await response.arrayBuffer());
      }).catch(() => { clip = undefined; });
      await resume;
    } catch {
      // The tray preference is still usable when audio is blocked.
    }
  };

  const stopPlaying = () => {
    playing?.stop();
    playing = undefined;
  };

  const notify = async () => {
    if (disposed || !enabled.value || !clip) return;
    const revision = preferenceRevision;
    const buffer = await clip;
    if (disposed || revision !== preferenceRevision || !enabled.value || !buffer || audio.state !== 'running') return;
    stopPlaying();
    const source = audio.createBufferSource();
    const volume = audio.createGain();
    source.buffer = buffer;
    volume.gain.value = .25;
    source.connect(volume).connect(audio.destination);
    source.onended = () => {
      if (playing === source) playing = undefined;
    };
    source.start();
    playing = source;
  };

  const toggle = async () => {
    const revision = ++preferenceRevision;
    enabled.value = !enabled.value;
    try {
      localStorage.setItem(soundKey, String(enabled.value));
    } catch {
      // The preference applies until the tab is closed.
    }
    if (enabled.value) {
      await unlockSound();
      if (revision === preferenceRevision) void notify();
    } else {
      stopPlaying();
    }
  };

  const dispose = async () => {
    disposed = true;
    lifetime.abort();
    stopPlaying();
    if (audio && audio.state !== 'closed') await audio.close();
  };

  return { enabled, toggle, unlockSound, notify, dispose };
};
