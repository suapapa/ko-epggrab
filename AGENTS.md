# AGENTS.md

이 문서는 AI 코딩 에이전트가 `ko-epggrab` 저장소에서 코드를 탐색, 수정, 검증할 때 참고해야 할 프로젝트 컨텍스트와 규칙을 정의합니다.

## 1. 프로젝트 개요

`ko-epggrab`은 한국의 11개 EPG 제공사(`KT`, `LG`, `SK`, `DAUM`, `NAVER`, `TVING`, `WAVVE`, `SPOTV`, `KBS`, `MBC`, `SBS`)로부터 방송 편성표를 직접 수집해 XMLTV를 생성하는 **Pure Go 단일 바이너리** 자동화 데몬입니다.

- **핵심 역할**:
  1. 11개 프로바이더의 전체 채널 목록(`channels.json`) 주기적 수집·캐싱
  2. 단일 YAML 설정(`config.yaml`)을 기반으로 선택 채널 편성표 수집 및 `xmltv.xml` 생성
  3. 생성된 `xmltv.xml`을 Tvheadend의 XMLTV Unix Domain Socket(`xmltv.sock`)으로 전송 및 `GET /xmltv.xml` 서빙
  4. 내장 웹 UI(`//go:embed web`)로 런타임 채널 선택·스케줄·옵션 변경 및 수동 실행/로그 확인

상세 설계: [`DESIGN_PURE_GO.md`](DESIGN_PURE_GO.md), [`DESIGN.md`](DESIGN.md), [`DESIGN_UI.md`](DESIGN_UI.md)

---

## 2. 기술 스택 및 환경

- **언어**: Pure Go (`go.mod` 기준 Go 1.27, CGO 미사용, Python/외부 CLI 의존성 없음)
- **주요 패키지**:
  - `gopkg.in/yaml.v3`: `config.yaml` 직렬화/역직렬화
  - `github.com/PuerkitoBio/goquery`: HTML 기반 프로바이더(`KT`, `DAUM`, `NAVER`) 파싱
  - `golang.org/x/time/rate`: 프로바이더별 TPS 레이트 리미터
  - `github.com/robfig/cron/v3`: 채널 목록 갱신 및 XMLTV 생성 주기 스케줄링
- **프론트엔드**: Vanilla HTML/CSS/ES6 (`web/`), Node 빌드 없음, `//go:embed`
- **컨테이너 & CI/CD**:
  - [`Dockerfile`](Dockerfile): `golang:alpine`에서 `CGO_ENABLED=0` 정적 바이너리 빌드 후 `alpine:3.21`(+ `ca-certificates`) 이미지로 복사 (`time/tzdata`는 Go 바이너리에 내장)
  - [`.github/workflows/docker-image.yml`](.github/workflows/docker-image.yml): `go vet`/`go test -race` 통과 후 `v*.*.*` 태그 푸시 시 multi-arch 이미지를 `ghcr.io/suapapa/ko-epggrab`에 배포

---

## 3. 디렉터리 및 파일 구조

- [`main.go`](main.go): 데몬 엔트리포인트 — Config / Engine / Scheduler / HTTP 서버 조립 및 `//go:embed web`
- [`internal/config/`](internal/config/): 환경 변수 경로 로드, `config.yaml` 로드/검증/원자 저장, `sync.RWMutex`
- [`internal/epg/`](internal/epg/): 도메인 모델(`Channel`, `Program`, `ChannelDB`), `HTTPClient`(UA/Referer/Proxy/Retry/RateLimit), `IDTemplate`(Go `text/template`), `Engine`, KST 시간 유틸
- [`internal/epg/providers/`](internal/epg/providers/): 11개 프로바이더 구현 + 픽스처 단위 테스트 + `//go:build live` 실서버 스모크 테스트
- [`internal/xmltv/`](internal/xmltv/): XMLTV 1.0 직렬화, 비허용 XML 문자 제거, `CAT_KO2EN`, 원자 파일 쓰기
- [`internal/socket/`](internal/socket/): Tvheadend `xmltv.sock` UDS 전송
- [`internal/scheduler/`](internal/scheduler/): Cron 동적 재등록, 단일 워커 락, 작업 상태, 로그 링 버퍼
- [`internal/server/`](internal/server/): REST API (`/api/*`, `/api/config.yaml`, `/xmltv.xml`) + 임베드 정적 파일 서빙
- [`web/`](web/): `index.html`, `style.css`, `app.js`
- [`docker-compose.yml`](docker-compose.yml): Tvheadend + 웹 UI 포트/`/conf` 볼륨 예제

---

## 4. 빌드, 실행 및 검증 방법

```sh
go vet ./...
go test -race ./...
go build -o ko-epggrab .
./ko-epggrab   # http://localhost:8080
```

실제 11개 프로바이더 라이브 스모크 테스트:
```sh
go test -tags=live -v ./internal/epg/providers/...
```

Docker:
```sh
docker build -t ko-epggrab:local .
```

---

## 5. 핵심 도메인 규칙 (Gotchas)

1. **타임존 (`Asia/Seoul`)**:
   - `internal/epg/timeutil.go`에서 `_ "time/tzdata"`를 임베드하여 OS tzdata 없이도 항상 `epg.KST` 기준으로 날짜와 XMLTV `+0900` 오프셋 계산
2. **채널 스키마**:
   - `service_id`는 모든 계층에서 `string`으로 정규화
   - 빈 `category`는 UI에서 `미분류`로 처리
   - `icon_url`, `id` 오버라이드 필드 보존
3. **프로바이더 파싱 주의사항**:
   - `KT`, `LG`, `DAUM`, `NAVER`, `SBS`는 종료시각이 없거나 불완전하므로 반드시 `ch.SetEndTimes()` 호출
   - `KT` HTML 응답은 `url.PathUnescape` 사용 (`url.QueryUnescape`는 `+`를 공백으로 망가뜨림)
   - JSON 응답에 숫자/문자열이 혼재하는 필드는 `flexString` / `flexInt` 사용
4. **동시성**:
   - 모든 스케줄/수동 작업은 단일 워커 뮤텍스로 직렬화 (작업 내부에서 프로바이더 단위는 `epg.parallel` 설정에 따라 병렬 실행)
   - 설정 읽기/쓰기는 `sync.RWMutex` + 원자 파일 교체(`tmp` → `rename`)
5. **UDS**:
   - Tvheadend `/config/epggrab` ↔ ko-epggrab `/epggrab` 동일 볼륨
   - 소켓 미존재 시에도 데몬/웹 서버는 계속 동작 (에러는 로그·상태에 기록)
6. **웹 자산**:
   - `web/`은 반드시 `//go:embed`로 바이너리에 포함. 외부 번들러 금지
7. **Git**:
   - `conf/`, `epg2xml_conf/`, `epggrab/`, `*.xml`, `*.sock`, 바이너리 등은 커밋하지 않음
