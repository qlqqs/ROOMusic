import { expect, it, vi } from "vitest";
import { installApiMock, type ApiMockRoute } from "../../e2e/support/api-mock";
import { artistDataOf, primaryArtistId } from "./artist-data";
import { artistBio } from "./artist-media-data";
import { releaseDetailOf } from "./catalog-data";

async function setup() {
  const register = vi.fn<(pattern: string, handler: (route: ApiMockRoute) => Promise<void>) => Promise<void>>();
  const mock = await installApiMock({ route: register }, { signedInAs: "curator" });
  const handler = register.mock.calls[0]?.[1];
  const release = mock.groups[0]?.representative;
  const artistId = primaryArtistId();
  const artists = artistDataOf();
  const detail = artists.details.get(artistId);
  if (handler === undefined || release === undefined || detail === undefined) throw new Error("缺少受控后端或样本");
  mock.artists = artists;

  const description = { ...artistBio, text: "这是一张合成专辑的介绍。" };
  const englishDescription = { ...description, lang: "en" as const, text: "A synthetic album description." };
  const englishBio = { ...artistBio, lang: "en" as const, text: "A synthetic artist biography." };
  detail.bio = artistBio;
  mock.releases.set(release.id, releaseDetailOf(release, { description }));
  mock.descriptionsByLang.set(release.id, { en: englishDescription });
  artists.biosByLang.set(artistId, { en: englishBio });

  const get = async (path: string) => {
    const fulfill = vi.fn<ApiMockRoute["fulfill"]>();
    await handler({
      request: () => ({
        method: () => "GET",
        url: () => `http://localhost${path}`,
        postData: () => null,
        postDataJSON: () => null,
        headers: () => ({}),
      }),
      fulfill,
      abort: async () => { throw new Error("请求被中断"); },
    });
    const reply = fulfill.mock.calls[0]?.[0];
    if (typeof reply?.body !== "string") throw new Error("缺少 JSON 响应");
    return { status: reply.status, body: JSON.parse(reply.body) as unknown };
  };
  return { mock, artists, release, artistId, description, englishDescription, englishBio, get };
}

it("管理员按语言读取简介和介绍，缺少所选语言时返回 null", async () => {
  const { mock, artists, release, artistId, description, englishDescription, englishBio, get } = await setup();
  const bio = `/api/v1/artists/${artistId}/bio?lang=`;
  const intro = `/api/v1/releases/${release.id}/description?lang=`;

  expect(await get(`${bio}zh`)).toEqual({ status: 200, body: { bio: artistBio } });
  expect(await get(`${bio}en`)).toEqual({ status: 200, body: { bio: englishBio } });
  expect(await get(`${intro}zh`)).toEqual({ status: 200, body: { description } });
  expect(await get(`${intro}en`)).toEqual({ status: 200, body: { description: englishDescription } });
  artists.biosByLang.delete(artistId);
  mock.descriptionsByLang.delete(release.id);
  expect(await get(`${bio}en`)).toEqual({ status: 200, body: { bio: null } });
  expect(await get(`${intro}en`)).toEqual({ status: 200, body: { description: null } });
});

it.each([["listener", 403], [null, 401]] as const)("会话 %s 读取指定语言的简介和介绍时返回 %s", async (session, status) => {
  const { mock, release, artistId, get } = await setup();
  mock.session = session;
  expect((await get(`/api/v1/artists/${artistId}/bio?lang=zh`)).status).toBe(status);
  expect((await get(`/api/v1/releases/${release.id}/description?lang=zh`)).status).toBe(status);
});
