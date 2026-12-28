# ko-epggrab

[한국의 OTA EPG](https://namu.wiki/w/%EC%A0%84%EC%9E%90%20%ED%94%84%EB%A1%9C%EA%B7%B8%EB%9E%A8%20%EC%95%88%EB%82%B4#s-2)는 부실하게 관리되고 있다.
일 예로 Tvheadend에서 지상파 OTA EPG만 쓰려 하면, 느린 속도에 부족한 정보까지 겹쳐 울화통이 터진다.

`ko-epggrab`은 한국의 11개 EPG 제공사(`KT`, `LG`, `SK`, `DAUM`, `NAVER`, `TVING`, `WAVVE`, `SPOTV`, `KBS`, `MBC`, `SBS`)로부터 방송 편성표를 직접 수집해 XMLTV(`xmltv.xml`)를 생성하고, Tvheadend Unix Domain Socket(`xmltv.sock`)으로 전송하는 **Pure Go 단일 바이너리** 데몬이다.
Python이나 외부 CLI 의존성 없이 단일 `config.yaml`과 내장 웹 UI만으로 동작한다.

![ko-epggrab 시스템 구조](_img/ko-epggrab.webp)

![ko-epggrab 웹 UI](_img/ko-epggrab-web.webp)

## 기능

- 11개 한국 EPG 프로바이더 Pure Go 네이티브 수집 (병렬 수집 및 프로바이더별 레이트 리밋 지원)
- 내장 웹 UI에서 프로바이더, 카테고리, 검색으로 채널 선택
- 단일 YAML 설정(`config.yaml`)으로 스케줄, 소켓 전송, XMLTV 옵션 관리 (`GET /api/config.yaml` 제공)
- 수동 채널 DB 갱신 / XMLTV 생성 및 실시간 실행 로그 확인
- `GET /xmltv.xml` HTTP 서빙 및 Tvheadend UDS(`xmltv.sock`) 자동 푸시

## 빠른 시작 (Docker)

[`docker-compose.yml`](docker-compose.yml)을 받아 Tvheadend와 함께 올린다.
핵심은 `epggrab_data` volume을 공유하는 것이다. Tvheadend는 `/config/epggrab`, ko-epggrab은 `/epggrab`에 마운트해 `xmltv.sock`을 같이 쓴다.

```sh
curl -fsSL -O https://raw.githubusercontent.com/suapapa/ko-epggrab/main/docker-compose.yml
docker compose up -d
```

1. 컨테이너 기동 후 `http://<host>:9982` 접속 (Tvheadend UI `:9981` 바로 옆 포트)
2. 채널 DB 갱신으로 전체 채널 목록 수집 (최초 기동 시 자동 실행)
3. 원하는 채널을 선택하고 저장 (`config.yaml`에 자동 반영)
4. XMLTV 생성 실행 (또는 Cron 대기)

## 환경 변수 (부트스트랩)

| 변수 | 기본값 (Docker) | 설명 |
| --- | --- | --- |
| `HTTP_ADDR` | `:8080` | 웹 UI / API 리스닝 주소 |
| `CONFIG_PATH` | `/conf/config.yaml` | 단일 런타임 YAML 설정 파일 경로 |
| `CHANNELS_CACHE_PATH` | `/conf/channels.json` | 전체 채널 DB 캐시 경로 |
| `XMLTV_PATH` | `/epggrab/xmltv.xml` | 생성 XMLTV 파일 경로 |
| `XMLTV_SOCK_PATH` | `/epggrab/xmltv.sock` | Tvheadend UDS 경로 |
| `CRON_CHANNEL_FETCH` | `0 0 * * 1` | 최초 `config.yaml` 생성 시 seed |
| `CRON_GENERATE_XMLTV` | `0 */12 * * *` | 최초 `config.yaml` 생성 시 seed |

## 로컬 개발

외부 런타임(Python 등) 없이 Go만으로 바로 빌드·실행할 수 있다.

```sh
go vet ./...
go test -race ./...
go build -o ko-epggrab .
./ko-epggrab
# → http://localhost:8080
```

실제 11개 프로바이더 서버 대상 라이브 스모크 테스트:

```sh
go test -tags=live -v ./internal/epg/providers/...
```

## Tvheadend 설정

![EPGGrabberModule](_img/EPGGrabberModule.png)
![EPGGrabberChannels](_img/EPGGrabberChannels.png)

## 참고 및 출처

- 상세 설계: [`DESIGN_PURE_GO.md`](DESIGN_PURE_GO.md), [`DESIGN.md`](DESIGN.md), [`DESIGN_UI.md`](DESIGN_UI.md)
- 프로바이더 엔드포인트 및 XMLTV 매핑 참고: [`epg2xml/epg2xml`](https://github.com/epg2xml/epg2xml) (BSD-3-Clause)

## License

[MIT](LICENSE)
