import { textToSpeech } from '@kit.CoreSpeechKit';
import { hilog } from '@kit.PerformanceAnalysisKit';

const DOMAIN = 0x0000;
const TAG = 'FeedWeirTTS';

@ObservedV2
export class TtsController {
  @Trace isSpeaking: boolean = false;
  @Trace speakingEntryId: number = 0;

  private engine: textToSpeech.TextToSpeechEngine | null = null;
  private reqSeq: number = 0;

  private async ensureEngine(): Promise<textToSpeech.TextToSpeechEngine> {
    if (this.engine) {
      return this.engine;
    }
    const extra: Record<string, Object> = {
      'style': 'interaction-broadcast',
      'locate': 'CN',
      'name': 'FeedWeirTtsEngine'
    };
    const params: textToSpeech.CreateEngineParams = {
      language: 'zh-CN',
      person: 0,
      online: 1,
      extraParams: extra
    };
    const created = await textToSpeech.createEngine(params);
    const listener: textToSpeech.SpeakListener = {
      onStart: () => {
        this.isSpeaking = true;
      },
      onComplete: () => {
        this.isSpeaking = false;
        this.speakingEntryId = 0;
      },
      onStop: () => {
        this.isSpeaking = false;
        this.speakingEntryId = 0;
      },
      onError: (_requestId: string, errorCode: number, errorMessage: string) => {
        this.isSpeaking = false;
        this.speakingEntryId = 0;
        hilog.warn(DOMAIN, TAG, 'TTS error %{public}d: %{public}s', errorCode, errorMessage);
      }
    };
    created.setListener(listener);
    this.engine = created;
    return created;
  }

  async speak(entryId: number, rawText: string): Promise<void> {
    const clean = rawText
      .replace(/<[^>]+>/g, ' ')
      .replace(/&nbsp;/gi, ' ')
      .replace(/\s+/g, ' ')
      .trim()
      .substring(0, 9000);
    if (!clean) {
      throw new Error('当前文章没有可朗读的文本内容');
    }
    if (this.isSpeaking && this.speakingEntryId === entryId) {
      this.stop();
      return;
    }
    this.stop();
    const eng = await this.ensureEngine();
    this.reqSeq += 1;
    const reqId = `fwtts${this.reqSeq}`;
    const speakExtra: Record<string, Object> = {
      'queueMode': 0,
      'speed': 1.0,
      'volume': 1.0,
      'pitch': 1.0
    };
    const speakParams: textToSpeech.SpeakParams = {
      requestId: reqId,
      extraParams: speakExtra
    };
    this.speakingEntryId = entryId;
    this.isSpeaking = true;
    eng.speak(clean, speakParams);
  }

  stop(): void {
    if (this.engine) {
      try {
        if (this.engine.isBusy()) {
          this.engine.stop();
        }
      } catch {
        // ignore stop failure
      }
    }
    this.isSpeaking = false;
    this.speakingEntryId = 0;
  }

  release(): void {
    this.stop();
    if (this.engine) {
      try {
        this.engine.shutdown();
      } catch {
        // ignore shutdown error
      }
      this.engine = null;
    }
  }
}
