import { media } from '@kit.MediaKit';
import { avSession } from '@kit.AVSessionKit';
import { backgroundTaskManager } from '@kit.BackgroundTasksKit';
import { common, wantAgent } from '@kit.AbilityKit';
import { hilog } from '@kit.PerformanceAnalysisKit';
import { PodcastTrack } from '../model/Types';

const DOMAIN = 0x0000;
const TAG = 'FeedWeirPodcastPlayer';

@ObservedV2
export class PodcastPlayer {
  @Trace activeTrack: PodcastTrack | null = null;
  @Trace isPlaying: boolean = false;
  @Trace isBuffering: boolean = false;
  @Trace positionMs: number = 0;
  @Trace durationMs: number = 0;
  @Trace playbackRate: number = 1.0;

  private player: media.AVPlayer | null = null;
  private session: avSession.AVSession | null = null;
  private appContext: common.Context | null = null;
  private playSeq: number = 0;
  private bgTaskRunning: boolean = false;

  init(context: common.Context): void {
    this.appContext = context;
  }

  private async ensurePlayerAndSession(): Promise<void> {
    if (!this.player) {
      const av = await media.createAVPlayer();
      this.bindPlayerCallbacks(av);
      this.player = av;
    }
    if (!this.session && this.appContext) {
      const sess = await avSession.createAVSession(this.appContext, 'FeedWeirPodcast', 'audio');
      sess.on('play', () => {
        void this.resume();
      });
      sess.on('pause', () => {
        void this.pause();
      });
      sess.on('stop', () => {
        void this.stop();
      });
      sess.on('seek', (time: number) => {
        void this.seekTo(time);
      });
      await sess.activate();
      this.session = sess;
    }
  }

  private async startContinuousTask(): Promise<void> {
    if (this.bgTaskRunning || !this.appContext) {
      return;
    }
    try {
      const wantAgentInfo: wantAgent.WantAgentInfo = {
        wants: [
          {
            bundleName: 'com.feedweir.harmonyos',
            abilityName: 'EntryAbility'
          }
        ],
        actionType: wantAgent.OperationType.START_ABILITY,
        requestCode: 0,
        actionFlags: [wantAgent.WantAgentFlags.UPDATE_PRESENT_FLAG]
      };
      const agent = await wantAgent.getWantAgent(wantAgentInfo);
      await backgroundTaskManager.startBackgroundRunning(
        this.appContext,
        backgroundTaskManager.BackgroundMode.AUDIO_PLAYBACK,
        agent
      );
      this.bgTaskRunning = true;
    } catch (err) {
      hilog.warn(DOMAIN, TAG, 'startBackgroundRunning skipped: %{public}s', String(err));
    }
  }

  private async stopContinuousTask(): Promise<void> {
    if (!this.bgTaskRunning || !this.appContext) {
      return;
    }
    try {
      await backgroundTaskManager.stopBackgroundRunning(this.appContext);
    } catch {
      // ignore stop error
    }
    this.bgTaskRunning = false;
  }

  private bindPlayerCallbacks(av: media.AVPlayer): void {
    av.on('stateChange', (state: string) => {
      hilog.info(DOMAIN, TAG, 'AVPlayer stateChange: %{public}s', state);
      if (state === 'initialized') {
        void av.prepare();
      } else if (state === 'prepared') {
        this.isBuffering = false;
        this.applySpeedToPlayer(av);
        void av.play();
      } else if (state === 'playing') {
        this.isPlaying = true;
        this.isBuffering = false;
        void this.startContinuousTask();
        void this.syncSessionPlaybackState();
      } else if (state === 'paused') {
        this.isPlaying = false;
        this.isBuffering = false;
        void this.syncSessionPlaybackState();
      } else if (state === 'completed' || state === 'stopped') {
        this.isPlaying = false;
        this.isBuffering = false;
        if (state === 'completed') {
          this.positionMs = this.durationMs;
        }
        void this.stopContinuousTask();
        void this.syncSessionPlaybackState();
      } else if (state === 'idle') {
        this.isPlaying = false;
      }
    });

    av.on('durationUpdate', (duration: number) => {
      if (duration >= 0) {
        this.durationMs = duration;
        void this.syncSessionMetadata();
      }
    });

    av.on('timeUpdate', (time: number) => {
      if (time >= 0) {
        this.positionMs = time;
      }
    });

    av.on('error', (err) => {
      this.isPlaying = false;
      this.isBuffering = false;
      void this.stopContinuousTask();
      hilog.error(DOMAIN, TAG, 'AVPlayer error: %{public}s', err.message);
    });
  }

  private mapSpeedEnum(rate: number): media.PlaybackSpeed {
    if (rate >= 1.9) {
      return media.PlaybackSpeed.SPEED_FORWARD_2_00_X;
    }
    if (rate >= 1.4) {
      return media.PlaybackSpeed.SPEED_FORWARD_1_50_X;
    }
    if (rate >= 1.15) {
      return media.PlaybackSpeed.SPEED_FORWARD_1_25_X;
    }
    if (rate < 0.9) {
      return media.PlaybackSpeed.SPEED_FORWARD_0_75_X;
    }
    return media.PlaybackSpeed.SPEED_FORWARD_1_00_X;
  }

  private applySpeedToPlayer(av: media.AVPlayer): void {
    try {
      av.setSpeed(this.mapSpeedEnum(this.playbackRate));
    } catch (err) {
      hilog.warn(DOMAIN, TAG, 'setSpeed failed: %{public}s', String(err));
    }
  }

  private async syncSessionMetadata(): Promise<void> {
    if (!this.session || !this.activeTrack) {
      return;
    }
    try {
      const metadata: avSession.AVMetadata = {
        assetId: String(this.activeTrack.entryId),
        title: this.activeTrack.title,
        artist: this.activeTrack.feedTitle,
        duration: this.durationMs > 0 ? this.durationMs : undefined
      };
      await this.session.setAVMetadata(metadata);
    } catch {
      // ignore metadata sync errors
    }
  }

  private async syncSessionPlaybackState(): Promise<void> {
    if (!this.session) {
      return;
    }
    try {
      const pbState: avSession.AVPlaybackState = {
        state: this.isPlaying
          ? avSession.PlaybackState.PLAYBACK_STATE_PLAY
          : avSession.PlaybackState.PLAYBACK_STATE_PAUSE,
        speed: this.playbackRate,
        position: {
          elapsedTime: this.positionMs,
          updateTime: Date.now()
        }
      };
      await this.session.setAVPlaybackState(pbState);
    } catch {
      // ignore playback state sync errors
    }
  }

  async playTrack(track: PodcastTrack): Promise<void> {
    const seq = ++this.playSeq;
    await this.ensurePlayerAndSession();
    if (seq !== this.playSeq) {
      return;
    }
    const av = this.player;
    if (!av) {
      return;
    }
    this.activeTrack = track;
    this.positionMs = 0;
    this.durationMs = 0;
    this.isBuffering = true;
    await av.reset();
    if (seq !== this.playSeq) {
      return;
    }
    await this.syncSessionMetadata();
    if (seq !== this.playSeq) {
      return;
    }
    av.url = track.url;
  }

  async resume(): Promise<void> {
    if (!this.player) {
      return;
    }
    if (this.player.state === 'completed') {
      this.player.seek(0);
    }
    await this.player.play();
  }

  async pause(): Promise<void> {
    if (!this.player) {
      return;
    }
    await this.player.pause();
  }

  async togglePlay(): Promise<void> {
    if (this.isPlaying) {
      await this.pause();
    } else {
      await this.resume();
    }
  }

  async seekTo(ms: number): Promise<void> {
    if (!this.player) {
      return;
    }
    const clamped = Math.max(0, Math.min(ms, this.durationMs > 0 ? this.durationMs : ms));
    this.positionMs = clamped;
    this.player.seek(clamped);
    await this.syncSessionPlaybackState();
  }

  async seekBy(deltaMs: number): Promise<void> {
    await this.seekTo(this.positionMs + deltaMs);
  }

  async cycleSpeed(): Promise<void> {
    const rates = [0.75, 1.0, 1.25, 1.5, 2.0];
    const curIdx = rates.findIndex((r) => Math.abs(r - this.playbackRate) < 0.05);
    const nextRate = rates[(curIdx + 1) % rates.length];
    this.playbackRate = nextRate;
    if (this.player && (this.player.state === 'prepared' || this.player.state === 'playing' || this.player.state === 'paused')) {
      this.applySpeedToPlayer(this.player);
    }
    await this.syncSessionPlaybackState();
  }

  async stop(): Promise<void> {
    this.playSeq += 1;
    if (this.player) {
      try {
        await this.player.reset();
      } catch {
        // ignore reset error
      }
    }
    await this.stopContinuousTask();
    this.activeTrack = null;
    this.isPlaying = false;
    this.isBuffering = false;
    this.positionMs = 0;
    this.durationMs = 0;
    await this.syncSessionPlaybackState();
  }

  async release(): Promise<void> {
    this.playSeq += 1;
    await this.stopContinuousTask();
    if (this.player) {
      try {
        await this.player.release();
      } catch {
        // ignore release error
      }
      this.player = null;
    }
    if (this.session) {
      try {
        await this.session.deactivate();
        await this.session.destroy();
      } catch {
        // ignore session destroy error
      }
      this.session = null;
    }
    this.activeTrack = null;
    this.isPlaying = false;
    this.isBuffering = false;
  }
}
