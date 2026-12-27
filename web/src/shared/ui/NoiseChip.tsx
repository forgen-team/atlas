import { Chip } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { setIncludeNoise, useIncludeNoise } from "@/src/shared/lib/noise";

/**
 * "테스트·생성 파일 포함 ×" 칩(재설계 §2-8·결정 10): 스위치는 설정 › 노이즈 빼기 한 곳, 켜져 있을 때만
 * 코드·묻기 도구줄에 이 칩이 보이고 글자 뒤 × 를 누르면 끈다. 꺼져 있으면 아무것도 그리지 않는다.
 */
export function NoiseChip() {
  const t = useT();
  const on = useIncludeNoise();
  if (!on) { return null; }
  return <Chip onRemove={() => setIncludeNoise(false)}>{t("common.noise.chip")}</Chip>;
}
