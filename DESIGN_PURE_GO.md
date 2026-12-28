# ko-epggrab Pure Go 재구현 및 YAML 설정 개편 계획서

> 작업 브랜치: `feat/pure-go`
> 참고 업스트림: [`epg2xml/epg2xml`](https://github.com/epg2xml/epg2xml) (v2.9.1, BSD-3-Clause)

---

## 1. 배경 및 목표

### 1.1 현재 구조의 한계
현재 `ko-epggrab`은 Go 데몬이 외부 Python CLI(`epg2xml`)를 `os/exec` 서브프로세스로 호출하는 래퍼 구조입니다.
- **무거운 런타임 및 배포**: Go 단일 바이너리의 장점이 사라지고 `python:3.11-alpine`, `pip`, `requests`, `beautifulsoup4`, `epg2xml` 패키지 전체를 컨테이너에 포함해야 합니다.
- **불안정한 이중 설정 파일**: `epg2xml`이 실행 시 자신의 설정 파일(`epg2xml.json`)을 임의로 재포맷하는 특성 때문에 `ko-epggrab.json`을 별도 관리하고, 매 실행마다 `epg2xml.json`을 덮어쓴 뒤 `epg2xml run`을 **2회 연속 실행**하는 우회가 필요합니다.
- **제한된 제어력과 관측성**: 컨텍스트 취소(`context.Context`), 프로바이더별 부분 실패 격리, 네이티브 병렬 수집, 구조화된 로그 수집이 어렵습니다.

### 1.2 개편 목표
1. **Pure Go 단일 바이너리화**: Python 및 `epg2xml` 의존성을 완전히 제거하고, 11개 한국 EPG 프로바이더 수집과 XMLTV 생성을 Pure Go(CGO 없음)로 직접 구현합니다.
2. **YAML 기반 단일 설정 체계**: 기존 `ko-epggrab.json` / `epg2xml.json`과의 하위 호환을 포기하는 대신, 사람이 직접 읽고 편집하기 좋고 웹 UI와도 깔끔하게 연동되는 **단일 `config.yaml`** 로 설정을 재설계합니다.
3. **동등 이상의 기능 및 안정성**:
   - 기존 11개 프로바이더(`KT`, `LG`, `SK`, `DAUM`, `NAVER`, `TVING`, `WAVVE`, `SPOTV`, `KBS`, `MBC`, `SBS`) 기능 동등성 확보
   - Tvheadend XMLTV UDS(`xmltv.sock`) 및 `/xmltv.xml` HTTP 서빙 유지
   - 프로바이더 단위 병렬 수집 + 프로바이더별 레이트 리미터 + 부분 실패 허용(Partial Resilience)
4. **초경량 컨테이너 배포**: Python 런타임 제거로 Docker 이미지를 경량화하고, CI에서 업스트림 `epg2xml` 버전 조회 단계를 제거합니다.

### 1.3 비목표 (제거할 레거시 기능)
- `epg2xml`의 SQLite 내보내기/불러오기(`to_db` / `fromdb`)
- `epg2xml` 업스트림 v2.9.1에서 이미 폐기된 `GET_MORE_DETAILS` 옵션
- Python AST `eval` 기반 `ID_FORMAT` 표현식 (Go `text/template`으로 대체)
- 기존 `ko-epggrab.json` / `epg2xml.json` 자동 마이그레이션

---

## 2. 시스템 아키텍처

```mermaid
flowchart TB
    subgraph Browser["웹 브라우저"]
        UI["내장 웹 UI (//go:embed web)<br/>채널 선택 · 설정 편집 · 수동 실행 · 로그"]
    end

    subgraph Binary["ko-epggrab (Pure Go 단일 정적 바이너리)"]
        HTTP["internal/server<br/>REST API · 정적 UI · /xmltv.xml"]
        Cfg["internal/config<br/>config.yaml (sync.RWMutex, atomic write)"]
        Sched["internal/scheduler<br/>robfig/cron/v3 · 단일 워커 락 · 로그 링 버퍼"]
        Engine["internal/epg<br/>Engine · HTTPClient (Retry/RateLimit/Proxy)<br/>11개 Native Go Providers (병렬 실행)"]
        XML["internal/xmltv<br/>XMLTV 1.0 스트리밍 직렬화"]
        Sock["internal/socket<br/>UDS 전송 (xmltv.sock)"]
    end

    subgraph Storage["볼륨 스토리지"]
        ConfVol["/conf<br/>• config.yaml (단일 설정)<br/>• channels.json (채널 DB 캐시)"]
        EpgVol["/epggrab (Tvheadend 공유)<br/>• xmltv.xml<br/>• xmltv.sock"]
    end

    UI <-->|"HTTP / JSON"| HTTP
    HTTP <--> Cfg
    HTTP <--> Sched
    Cfg <-->|"Load / Save"| ConfVol
    Cfg -->|"Reload Cron"| Sched
    Sched --> Engine
    Engine <-->|"Read/Write Cache"| ConfVol
    Engine --> XML
    XML -->|"Atomic Write"| EpgVol
    Sched --> Sock
    Sock -->|"Write UDS"| EpgVol
    HTTP -.->|"GET /xmltv.xml"| EpgVol
```

---

## 3. YAML 기반 설정 체계 재설계

### 3.1 환경 변수 단순화 (인프라 경로·바인딩 전용)
기존 `EPG2XML_CHANNEL_CONF`, `EPG2XML_PROGRAM_CONF`, `KO_EPGGRAB_CONF` 등 `epg2xml` 흔적을 모두 정리합니다.

| 환경 변수 | 기본값 (로컬) | 기본값 (Docker) | 설명 |
| :--- | :--- | :--- | :--- |
| `HTTP_ADDR` | `:8080` | `:8080` | 웹 UI 및 API 서버 리스닝 주소 |
| `CONFIG_PATH` | `./conf/config.yaml` | `/conf/config.yaml` | 단일 런타임 YAML 설정 파일 경로 |
| `CHANNELS_CACHE_PATH` | `./conf/channels.json` | `/conf/channels.json` | 수집된 전체 채널 DB 캐시 경로 |
| `XMLTV_PATH` | `./epggrab/xmltv.xml` | `/epggrab/xmltv.xml` | 생성될 XMLTV 파일 경로 |
| `XMLTV_SOCK_PATH` | `./epggrab/xmltv.sock` | `/epggrab/xmltv.sock` | Tvheadend XMLTV Unix Domain Socket 경로 |

> **채널 캐시 포맷 선택**: 사람이 직접 편집하는 설정은 `config.yaml`로 두고, 2,200개 이상의 채널이 저장되는 기계 관리용 캐시는 파싱 속도와 크기를 고려해 `channels.json`을 기본으로 제안합니다(원하시면 YAML 통일도 가능).

### 3.2 `config.yaml` 스키마

대문자 평면 키(`FETCH_LIMIT`, `ADD_EPNUM_TO_TITLE`, `MY_CHANNELS`)를 계층형 `snake_case` YAML로 재구성합니다.

```yaml
version: 1

schedule:
  channel_fetch: "0 0 * * 1"      # 전체 채널 DB 갱신 Cron (매주 월요일 00:00)
  xmltv_generate: "0 */12 * * *"  # XMLTV 생성 Cron (12시간마다)

output:
  send_to_socket: true            # 생성 완료 시 xmltv.sock으로 자동 전송

epg:
  fetch_days: 2                   # 수집 일수 (1~7, 프로바이더 최대치로 자동 제한)
  parallel: true                  # 프로바이더 단위 병렬 수집 여부
  http_proxy: ""                  # 선택: http://proxy.example.com:8080
  id_template: "{{.ServiceID}}.{{.Provider | lower}}"
  title:
    add_episode_num: true         # 제목 뒤에 "(12회)" 추가
    add_rebroadcast: false        # 제목 뒤에 "(재)" 추가
  xmltv:
    add_description: true         # <desc> 태그 생성
    add_channel_icon: true        # <channel>에 <icon> 포함
    use_xmltv_ns: false           # true: xmltv_ns, false: onscreen

channels:
  NAVER:
    - service_id: "814574"
      name: "KBS1"
    - service_id: "814575"
      name: "KBS2"
  KT:
    - service_id: "1"
      name: "ENA"
      no: "1"
  TVING:
    - service_id: "C00551"
      name: "tvN"
      # id: "custom.tvn"          # 선택: id_template 결과를 채널별로 덮어쓰기
      # icon_url: "https://..."   # 선택: 채널 아이콘 오버라이드
```

### 3.3 핵심 설계 원칙
- **`service_id` 문자열 정규화**: 기존 `epg2xml`에서 숫자/문자열이 혼재하던 `ServiceId`(`any`)를 모든 계층에서 `string`으로 통일합니다.
- **메타데이터 자동 동기화**: `channels`에는 최소 `service_id`만 있으면 동작하며, `name`, `no`, `category`, `icon_url`은 최신 `channels.json` DB에서 자동 보완됩니다(사용자가 `config.yaml`에 명시한 커스텀 `id` 등 오버라이드는 우선 존중).
- **안전한 `id_template` (Go `text/template`)**:
  - 기본값: `{{.ServiceID}}.{{.Provider | lower}}` (기존 `{ServiceId}.{Source.lower()}`와 동일한 출력, 예: `814574.naver`)
  - 제공 필드: `.ServiceID`, `.Provider`, `.Name`, `.No`, `.Category`
  - 제공 함수: `lower`, `upper`, `trim`, `replace`
  - 저장 시 템플릿 파싱·드라이런 검증 수행, XMLTV 생성 전 전체 선택 채널 간 **중복 Channel ID 검출** 수행.
- **원자적 저장**: 웹 UI에서 설정을 변경하면 `config.yaml.tmp` 작성 후 `os.Rename`으로 원자 교체하여 파일 손상을 방지합니다.

---

## 4. 패키지 구조 및 Go 의존성

### 4.1 디렉터리 구조
```text
ko-epggrab/
├── main.go                         # 진입점: 설정·스케줄러·HTTP 서버 조립, graceful shutdown
├── internal/
│   ├── config/
│   │   ├── config.go               # YAML 스키마, 기본값, 검증, atomic save, sync.RWMutex
│   │   └── config_test.go
│   ├── epg/
│   │   ├── model.go                # Channel, Program, Credit, ChannelDB, ChannelEntry
│   │   ├── provider.go             # Provider 인터페이스, Registry, IDTemplate
│   │   ├── client.go               # 공통 HTTP 클라이언트 (UA/Referer/Proxy/Retry/RateLimit)
│   │   ├── timeutil.go             # KST(+09:00) 고정 로케일, time_to_td, SetEndTimes
│   │   ├── engine.go               # FetchChannels / FetchPrograms 병렬 오케스트레이터
│   │   └── providers/
│   │       ├── kt.go               # POST form HTML (goquery)
│   │       ├── lg.go               # JSON API
│   │       ├── sk.go               # JSON API (bworld v2.9.1)
│   │       ├── daum.go             # GET HTML (goquery)
│   │       ├── naver.go            # JSON envelope + HTML fragment (goquery)
│   │       ├── tving.go            # JSON API (20ch 배치 × 3시간 윈도우)
│   │       ├── wavve.go            # JSON API (3시간 윈도우)
│   │       ├── spotv.go            # JSON API (일자별 전체 + 경계 중복제거)
│   │       ├── kbs.go              # HTML embedded JSON(채널) + JSON API(5ch 배치)
│   │       ├── mbc.go              # JSON API (TV/Radio/MBCPlus 3종 파서)
│   │       ├── sbs.go              # JSON API (static.cloud.sbs.co.kr)
│   │       ├── *_test.go           # 픽스처 기반 파싱 단위 테스트
│   │       └── live_test.go        # //go:build live 전수 실서버 스모크 테스트
│   ├── xmltv/
│   │   ├── writer.go               # XMLTV 직렬화, 비허용 문자 필터, CAT_KO2EN
│   │   └── writer_test.go
│   ├── socket/
│   │   └── uds.go                  # Tvheadend xmltv.sock UDS 전송
│   ├── scheduler/
│   │   ├── scheduler.go            # Cron 동적 재등록, 작업 직렬화, 상태 스냅샷
│   │   └── logbuf.go               # 동시성 안전 로그 링 버퍼
│   └── server/
│       ├── server.go               # REST API + /xmltv.xml + //go:embed web
│       └── server_test.go
└── web/
    ├── index.html
    ├── style.css
    └── app.js
```

### 4.2 외부 Go 의존성 (전부 Pure Go, CGO 미사용)
| 패키지 | 용도 | 비고 |
| :--- | :--- | :--- |
| `gopkg.in/yaml.v3` | `config.yaml` 직렬화/역직렬화 | 신규 추가 |
| `github.com/PuerkitoBio/goquery` | KT, DAUM, NAVER HTML CSS 셀렉터 파싱 | 신규 추가 (`golang.org/x/net/html` 기반) |
| `golang.org/x/time/rate` | 프로바이더별 TPS 레이트 리미터 | 신규 추가 |
| `github.com/robfig/cron/v3` | Cron 스케줄링 | 기존 유지 |
| *(제거)* `github.com/pkg/errors` | 표준 `fmt.Errorf("%w", err)`로 대체 | 의존성 축소 |

---

## 5. 11개 EPG 프로바이더 구현 매트릭스

`epg2xml` v2.9.1의 전체 프로바이더 분석 결과를 바탕으로 Go 구현 스펙을 정리합니다.

| 프로바이더 | 데이터 형식 | 최대 일수 | 기본 TPS | 종료시각 | 핵심 엔드포인트 및 특이사항 |
| :--- | :---: | :---: | :---: | :---: | :--- |
| **KT** | HTML (POST) | 제한없음 | 1.0 | 보정 필요 | `tv.kt.com/tv/channel/pChList.asp`, `pSchedule.asp` — URL-decode(`url.QueryUnescape`) 후 `tbody > tr` 파싱 |
| **LG** | JSON | 5일 | 1.0 | 보정 필요 | `lguplus.com/uhdc/fo/prdv/chnlgid/v1/tv-schedule-list` — 채널×일자 호출, 오늘 빈 응답 시 채널 스킵 |
| **SK** | JSON | 3일 | 1.0 | 제공 | `bworld.co.kr/services/channel-lineup/realtime_list`, `week-frmt-list` — 채널당 1회 호출로 3일치 조회 |
| **DAUM** | HTML (GET) | 7일 | 1.0 | 보정 필요 | `search.daum.net/search?DA=B3T&...` — 채널당 1회 호출로 7일치 24행 테이블 파싱, 연도 경계 보정 |
| **NAVER** | JSON+HTML | 제한없음 | 1.0 | 보정 필요 | `m.search.naver.com/p/csearch/content/nqapirender.nhn` — JSON `dataHtml` 필드 HTML 파싱 |
| **TVING** | JSON | 제한없음 | 3.0 | 제공 | `api.tving.com/v2/media/schedules` — 20채널 배치 × 3시간 윈도우 × 페이지네이션(`has_more`), 경계 중복 제거, 출연/감독/포스터 지원 |
| **WAVVE** | JSON | 제한없음 | 3.0 | 제공 | `apis.wavve.com/live/epgs` — `wavve-credential: none` 헤더, 전체 채널을 3시간 윈도우로 일괄 조회, 경계 중복 제거 |
| **SPOTV** | JSON | 5일 | 1.0 | 제공(자정 보정) | `spotvnow.co.kr/api/v3/channel`, `program/{day}` — 일자별 전체 채널 조회, 날짜 경계 중복 제거 |
| **KBS** | HTML+JSON | 7일 | 2.0 | 제공(역전 보정) | 채널: `onair.kbs.co.kr` 내 `window.adminChannelList` 정규식 추출 / 편성: `mediafactory` & `myk` API 5채널 배치, `schedule_unique_id` 중복 제거 |
| **MBC** | JSON | 제한없음 | 1.0 | 제공(자정 넘김) | `control.imbc.com/Schedule/{ONAIRWITHNVOD,TV,Radio,MBCPlus}` — TV/Radio/MBCPlus 3종 파서, 자정 이후 시간 역행 보정 |
| **SBS** | JSON | 제한없음 | 1.0 | 보정 필요 | `apis.sbs.co.kr/play-api/1.0/onair/channels`, `static.cloud.sbs.co.kr/schedule/{y}/{m}/{d}/{name}.json` — 지원 채널 11종 매핑 |

### 5.1 공통 기술 주의사항 및 대응
1. **타임존 독립성 (`Asia/Seoul`)**: Go 바이너리에 `_ "time/tzdata"`를 임베드하고 `time.LoadLocation("Asia/Seoul")`을 사용하여, `distroless`/`scratch` 환경이나 UTC 호스트에서도 날짜 계산과 XMLTV `+0900` 오프셋이 정확히 동작하도록 보장합니다.
2. **RE2 정규식 호환성**: 11개 프로바이더의 제목/부제/회차/재방 정규식을 전수 점검한 결과 모두 lookaround/backreference가 없어 Go 표준 `regexp`(RE2)로 100% 표현 가능합니다. 단, 한국어 실데이터 픽스처로 엣지 케이스 단위 테스트를 작성해 정확성을 검증합니다.
3. **WAF / TLS 핑거프린트 리스크**: `epg2xml`은 기본 `requests` + Chrome User-Agent/Referer로 동작하지만 선택적으로 `curl_cffi`를 지원합니다. 우선 표준 `net/http` + 현실적인 Chrome 헤더로 11개 프로바이더 라이브 스모크 테스트(`go test -tags=live`)를 수행하고, 특정 프로바이더가 Go TLS 핸드셰이크를 차단하는 경우에만 `utls` 기반 커스텀 `DialTLSContext` 적용을 검토합니다.
4. **부분 실패 허용 (Partial Resilience)**:
   - 채널 DB 갱신 시 일부 프로바이더가 실패하더라도 성공한 프로바이더의 캐시는 갱신하고, 실패한 프로바이더는 기존 캐시를 유지하며 에러 로그를 남깁니다.
   - XMLTV 생성 시 특정 채널/일자의 파싱 실패가 전체 XMLTV 생성을 중단시키지 않도록 격리하고, 요약 로그(성공/실패 프로바이더·채널·프로그램 수)를 기록합니다.
5. **종료시각 보정 (`SetEndTimes`)**: 종료시각을 제공하지 않는 5개 프로바이더(KT, LG, DAUM, NAVER, SBS)는 시작시각 정렬 후 다음 프로그램의 시작시각으로 보정하고, 마지막 프로그램은 익일 `00:00:00`으로 마감합니다.

---

## 6. XMLTV 직렬화 명세 (`internal/xmltv`)

Tvheadend, Jellyfin, Plex 등 XMLTV 소비자와 완전 호환되는 출력을 스트리밍으로 생성합니다.
- 헤더: `<?xml version="1.0" encoding="UTF-8"?>`, `<!DOCTYPE tv SYSTEM "xmltv.dtd">`, `<tv generator-info-name="ko-epggrab">`
- `<channel id="...">`: `<display-name>`(이름, 제공사, 번호 조합), 옵션에 따른 `<icon src="...">`
- `<programme start="YYYYMMDDHHMMSS +0900" stop="..." channel="...">`:
  - `<title lang="ko">`, `<sub-title lang="ko">` (`N부` 분리 및 회차/재방 접미 옵션 반영)
  - `<desc lang="ko">` (부제·방송·회차·장르·출연·제작·등급 + 원문 시놉시스 조합)
  - `<credits>` (`director` → `actor` → `writer` → ... 표준 순서 정렬)
  - `<category lang="ko">` + 영문 표준 매핑 `<category lang="en">` (14개 장르 매핑)
  - `<keyword lang="ko">`, `<icon src="...">`
  - `<episode-num system="onscreen|xmltv_ns">`
  - `<previously-shown/>`
  - `<rating system="KR"><value>전체 관람가 | N세 이상 관람가</value></rating>`
- XML 1.0 비허용 제어문자 제거 필터 적용 및 임시 파일 작성 후 원자적 `Rename`으로 불완전한 `xmltv.xml` 서빙/전송을 방지합니다.

---

## 7. 웹 UI 및 REST API 개편

기존 3-탭 UI(`채널 선택`, `스케줄 · 설정`, `실행 로그`)와 디자인 시스템(`web/style.css`)은 유지하면서 새 YAML 설정 구조에 맞게 깔끔하게 정리합니다.

| 항목 | 기존 | 개편 후 |
| :--- | :--- | :--- |
| 설정 탭 제목 | `epg2xml 전역 옵션` | `EPG 수집 · XMLTV 옵션` |
| 제거 옵션 | `추가 상세정보 크롤링 (GET_MORE_DETAILS)` | 삭제 |
| 추가 옵션 | *(없음)* | `프로바이더 병렬 수집 (parallel)` 토글 |
| ID 형식 기본값 | `{ServiceId}.{Source.lower()}` | `{{.ServiceID}}.{{.Provider | lower}}` |
| 인프라 경로 박스 | `KO_EPGGRAB_CONF`, `EPG2XML_*` 5종 | `CONFIG_PATH`, `CHANNELS_CACHE_PATH`, `XMLTV_PATH`, `XMLTV_SOCK_PATH` 4종 |
| API 확장 | `GET/PUT /api/config` (JSON) | 새 스키마로 정리 + `GET /api/config.yaml` (YAML 원본 조회/다운로드) |

---

## 8. 컨테이너 · CI/CD · 문서 변경 계획

1. **`Dockerfile` 경량화**:
   - Builder: `golang:alpine` (`CGO_ENABLED=0 go build -trimpath -ldflags="-s -w"`)
   - Runtime: `gcr.io/distroless/static-debian12:nonroot` 또는 `alpine` (`ca-certificates`만 포함, 타임존은 Go 바이너리에 `time/tzdata` 내장)
   - Python / `pip` / `git` / `EPG2XML_VERSION` 완전 제거
2. **`.github/workflows/docker-image.yml`**:
   - 업스트림 `epg2xml` 릴리스 조회 잡(`resolve`) 및 주간 재빌드 트리거 제거
   - `go vet ./... && go test ./...` 검증 단계 추가 후 multi-arch(`linux/amd64`, `linux/arm64`) 빌드·푸시
3. **문서 갱신**: `AGENTS.md`, `README.md`, `docker-compose.yml`, `.gitignore`(`conf/` 추가) 업데이트

---

## 9. 단계별 구현 로드맵

### Phase 1 — 코어 인프라 및 YAML 설정
- [x] `go.mod` 의존성 정리 (`yaml.v3`, `goquery`, `x/time/rate` 추가, `pkg/errors` 제거)
- [x] `internal/config`: YAML 설정 로드/검증/원자 저장 + 단위 테스트
- [x] `internal/epg`: 도메인 모델, `Provider` 인터페이스, `IDTemplate`, `HTTPClient`(retry/rate-limit/proxy), `timeutil`
- [x] `internal/xmltv`: XMLTV 직렬화기 + 단위 테스트
- [x] `internal/socket`: UDS 전송 모듈

### Phase 2 — 11개 프로바이더 Pure Go 구현 및 검증
- [x] Group A (단순 JSON): `SK`, `LG`, `SPOTV`, `SBS` + 픽스처 테스트
- [x] Group B (복합 JSON): `TVING`, `WAVVE`, `KBS`, `MBC` + 픽스처 테스트
- [x] Group C (HTML 파싱): `NAVER`, `KT`, `DAUM` + 픽스처 테스트
- [x] `internal/epg/provider.go`: 채널 DB 갱신/캐시 병합 + 병렬 편성표 수집 오케스트레이터
- [x] `-tags=live` 통합 테스트로 11개 프로바이더 실서버 동작 및 TLS/WAF 차단 여부 전수 확인

### Phase 3 — 스케줄러 · 웹 서버 · 프론트엔드 통합
- [x] `internal/scheduler`, `internal/server`, `main.go` 리팩터링 (기존 `epg2xml.go` 등 루트 레거시 파일 제거)
- [x] `web/index.html`, `web/app.js` 새 API 및 설정 옵션 반영
- [x] 로컬 E2E 검증: 최초 부팅 → 채널 DB 갱신 → 웹 UI 채널 선택 → `config.yaml` 저장 → XMLTV 생성 → `/xmltv.xml` 검증

### Phase 4 — Docker · CI/CD · 문서 마감
- [x] `Dockerfile`, `docker-compose.yml`, `.github/workflows/docker-image.yml`, `.gitignore` 개편
- [x] `AGENTS.md`, `README.md`, `site/` 업데이트
- [x] `go vet ./...`, `go test -race ./...`, `docker build` 최종 검증

---

## 10. 확정된 설계 결정

1. **프로바이더 범위**: 11개 전체 (`KT`, `LG`, `SK`, `DAUM`, `NAVER`, `TVING`, `WAVVE`, `SPOTV`, `KBS`, `MBC`, `SBS`) 구현
2. **설정 및 채널 캐시 분리**: 런타임 설정은 `config.yaml`, 채널 DB 캐시는 `channels.json`으로 분리
3. **Docker 베이스 이미지**: `alpine` (`ca-certificates` 포함, `time/tzdata` Go 바이너리 내장)
4. **YAML 채널 선택 구조**: 제공사별 개별 채널 목록(`channels.<PROVIDER>: [{service_id, ...}]`)으로 웹 UI와 1:1 단순 매핑
