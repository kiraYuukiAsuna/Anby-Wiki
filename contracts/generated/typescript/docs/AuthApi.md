# AuthApi

All URIs are relative to *http://localhost:3000*

| Method | HTTP request | Description |
|------------- | ------------- | -------------|
| [**createCLIAuthCode**](AuthApi.md#createcliauthcodeoperation) | **POST** /api/v1/auth/cli/codes | 创建一次性 CLI 授权码 |
| [**createMachineActor**](AuthApi.md#createmachineactoroperation) | **POST** /api/v1/machine-actors | 真人管理员创建所属账户管理的 AI 或 Import Actor |
| [**decideOAuthAuthorize**](AuthApi.md#decideoauthauthorize) | **POST** /api/v1/oauth/authorize | 提交 OAuth 2.0 授权同意或拒绝决定 |
| [**deleteCLIAuthCode**](AuthApi.md#deletecliauthcode) | **DELETE** /api/v1/auth/cli/codes/{id} | 删除当前账号尚未兑换的一次性 CLI 授权码 |
| [**deleteCLITokenRecord**](AuthApi.md#deleteclitokenrecord) | **DELETE** /api/v1/auth/cli/token-records/{id} | 删除当前账号的单个已失效 CLI 授权记录 |
| [**deleteInactiveCLITokenRecords**](AuthApi.md#deleteinactiveclitokenrecords) | **DELETE** /api/v1/auth/cli/token-records | 删除当前账号的已失效 CLI Token 记录 |
| [**forgotPassword**](AuthApi.md#forgotpasswordoperation) | **POST** /api/v1/auth/forgot-password | 向已验证邮箱发送恢复链接，响应不透露账号是否存在 |
| [**getOAuthJWKS**](AuthApi.md#getoauthjwks) | **GET** /.well-known/jwks.json | 获取 JWT Access Token 公钥集（RFC 7517 JWKS） |
| [**getOAuthServerMetadata**](AuthApi.md#getoauthservermetadata) | **GET** /.well-known/oauth-authorization-server | 获取 OAuth 2.0 授权服务器元数据（RFC 8414） |
| [**getSession**](AuthApi.md#getsession) | **GET** /api/v1/auth/session | 获取当前 OAuth 2.0 Bearer 令牌对应的 Actor 与授权信息 |
| [**inspectOAuthAuthorize**](AuthApi.md#inspectoauthauthorize) | **GET** /api/v1/oauth/authorize | 校验 OAuth 2.0 授权请求并返回同意页所需元数据 |
| [**listCLIMachineActors**](AuthApi.md#listclimachineactors) | **GET** /api/v1/auth/cli/actors | 列出当前账户可绑定的机器 Actor |
| [**listCLITokens**](AuthApi.md#listclitokens) | **GET** /api/v1/auth/cli/tokens | 列出当前账号及其机器 Actor 的 CLI Token |
| [**listMachineActors**](AuthApi.md#listmachineactors) | **GET** /api/v1/machine-actors | 管理员查看当前 Wiki 的机器 Actor |
| [**login**](AuthApi.md#loginoperation) | **POST** /api/v1/auth/login | 使用用户名或邮箱和密码登录并签发 OAuth 2.0 令牌 |
| [**logout**](AuthApi.md#logoutoperation) | **POST** /api/v1/auth/logout | 吊销当前 OAuth 授权会话及关联 Access/Refresh Token |
| [**oauthIntrospect**](AuthApi.md#oauthintrospect) | **POST** /oauth/introspect | OAuth 2.0 令牌自省端点（RFC 7662） |
| [**oauthRevoke**](AuthApi.md#oauthrevoke) | **POST** /oauth/revoke | OAuth 2.0 令牌吊销端点（RFC 7009） |
| [**oauthToken**](AuthApi.md#oauthtoken) | **POST** /oauth/token | OAuth 2.0 令牌端点（授权码兑换与刷新令牌轮换） |
| [**register**](AuthApi.md#registeroperation) | **POST** /api/v1/auth/register | 注册本地账号并签发 OAuth 2.0 令牌 |
| [**resetPassword**](AuthApi.md#resetpassword) | **POST** /api/v1/auth/reset-password | 一次性重置密码并撤销本人及管理的机器账号凭证 |
| [**revokeCLIToken**](AuthApi.md#revokeclitoken) | **DELETE** /api/v1/auth/cli/tokens/{id} | 撤销当前账号的指定 CLI Token |
| [**setMachineActorStatus**](AuthApi.md#setmachineactorstatusoperation) | **PUT** /api/v1/machine-actors/{id}/status | 真人管理员启用或停用当前 Wiki 的机器 Actor |
| [**verifyEmail**](AuthApi.md#verifyemail) | **POST** /api/v1/auth/verify-email | 一次性确认邮箱或变更邮箱；变更后撤销全部凭证 |
| [**verifyMFA**](AuthApi.md#verifymfa) | **POST** /api/v1/auth/mfa/verify | 消费密码验证后签发的 MFA challenge 并建立会话 |



## createCLIAuthCode

> CLIAuthCode createCLIAuthCode(createCLIAuthCodeRequest)

创建一次性 CLI 授权码

仅浏览器 Session 可调用。授权码十分钟内有效且只能兑换一次；响应中的明文码 不会再次返回，服务端只持久化 SHA-256。可选择本人创建且所属 Wiki 仍有管理员 权限的机器 Actor；省略 actor_id 时使用当前真人身份。机器身份只读所属 Wiki、 创建与提交提案，最终必须人工审核。

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { CreateCLIAuthCodeOperationRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  const body = {
    // CreateCLIAuthCodeRequest
    createCLIAuthCodeRequest: ...,
  } satisfies CreateCLIAuthCodeOperationRequest;

  try {
    const data = await api.createCLIAuthCode(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **createCLIAuthCodeRequest** | [CreateCLIAuthCodeRequest](CreateCLIAuthCodeRequest.md) |  | |

### Return type

[**CLIAuthCode**](CLIAuthCode.md)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **201** | 一次性授权码 |  -  |
| **400** | 请求格式错误 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## createMachineActor

> MachineActor createMachineActor(idempotencyKey, createMachineActorRequest)

真人管理员创建所属账户管理的 AI 或 Import Actor

同一 Wiki 的 Idempotency-Key 重试返回原 Actor；创建配置不一致返回 409。

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { CreateMachineActorOperationRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  const body = {
    // string
    idempotencyKey: idempotencyKey_example,
    // CreateMachineActorRequest
    createMachineActorRequest: ...,
  } satisfies CreateMachineActorOperationRequest;

  try {
    const data = await api.createMachineActor(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **idempotencyKey** | `string` |  | [Defaults to `undefined`] |
| **createMachineActorRequest** | [CreateMachineActorRequest](CreateMachineActorRequest.md) |  | |

### Return type

[**MachineActor**](MachineActor.md)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **201** | 新建或幂等返回的机器 Actor |  -  |
| **400** | 请求格式错误 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **409** | 并发冲突（含陈旧基线、幂等键冲突） |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## decideOAuthAuthorize

> OAuthAuthorizeResult decideOAuthAuthorize(oAuthAuthorizeDecisionRequest)

提交 OAuth 2.0 授权同意或拒绝决定

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { DecideOAuthAuthorizeRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  const body = {
    // OAuthAuthorizeDecisionRequest
    oAuthAuthorizeDecisionRequest: ...,
  } satisfies DecideOAuthAuthorizeRequest;

  try {
    const data = await api.decideOAuthAuthorize(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **oAuthAuthorizeDecisionRequest** | [OAuthAuthorizeDecisionRequest](OAuthAuthorizeDecisionRequest.md) |  | |

### Return type

[**OAuthAuthorizeResult**](OAuthAuthorizeResult.md)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 返回回调跳转地址或 OOB 一次性授权码 |  -  |
| **400** | 请求格式错误 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## deleteCLIAuthCode

> deleteCLIAuthCode(id)

删除当前账号尚未兑换的一次性 CLI 授权码

仅删除待兑换且未过期的授权码；不会影响已经兑换出的 OAuth 授权。

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { DeleteCLIAuthCodeRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  const body = {
    // string
    id: 38400000-8cf0-11bd-b23e-10b96e4ef00d,
  } satisfies DeleteCLIAuthCodeRequest;

  try {
    const data = await api.deleteCLIAuthCode(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **id** | `string` |  | [Defaults to `undefined`] |

### Return type

`void` (Empty response body)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **204** | 授权码已删除 |  -  |
| **400** | 请求格式错误 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **404** | 资源不存在 |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## deleteCLITokenRecord

> deleteCLITokenRecord(id)

删除当前账号的单个已失效 CLI 授权记录

只允许删除已撤销或已过期的记录；active 授权必须先撤销。

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { DeleteCLITokenRecordRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  const body = {
    // string
    id: 38400000-8cf0-11bd-b23e-10b96e4ef00d,
  } satisfies DeleteCLITokenRecordRequest;

  try {
    const data = await api.deleteCLITokenRecord(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **id** | `string` |  | [Defaults to `undefined`] |

### Return type

`void` (Empty response body)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **204** | 记录已删除 |  -  |
| **400** | 请求格式错误 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **404** | 资源不存在 |  -  |
| **409** | 并发冲突（含陈旧基线、幂等键冲突） |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## deleteInactiveCLITokenRecords

> DeleteCLITokenRecordsResult deleteInactiveCLITokenRecords()

删除当前账号的已失效 CLI Token 记录

只删除已撤销或已过期的记录；不会影响仍有效的 Token。

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { DeleteInactiveCLITokenRecordsRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  try {
    const data = await api.deleteInactiveCLITokenRecords();
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters

This endpoint does not need any parameter.

### Return type

[**DeleteCLITokenRecordsResult**](DeleteCLITokenRecordsResult.md)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 已删除记录数 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## forgotPassword

> ForgotPassword202Response forgotPassword(forgotPasswordRequest)

向已验证邮箱发送恢复链接，响应不透露账号是否存在

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { ForgotPasswordOperationRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const api = new AuthApi();

  const body = {
    // ForgotPasswordRequest
    forgotPasswordRequest: ...,
  } satisfies ForgotPasswordOperationRequest;

  try {
    const data = await api.forgotPassword(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **forgotPasswordRequest** | [ForgotPasswordRequest](ForgotPasswordRequest.md) |  | |

### Return type

[**ForgotPassword202Response**](ForgotPassword202Response.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **202** | 已受理 |  -  |
| **400** | 请求格式错误 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **429** | 触发限流，需退避后重试 |  * Retry-After - 建议等待的秒数 <br>  * X-RateLimit-Limit - 当前窗口配额 <br>  * X-RateLimit-Remaining - 当前窗口剩余配额 <br>  |
| **503** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## getOAuthJWKS

> OAuthJWKS getOAuthJWKS()

获取 JWT Access Token 公钥集（RFC 7517 JWKS）

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { GetOAuthJWKSRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const api = new AuthApi();

  try {
    const data = await api.getOAuthJWKS();
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters

This endpoint does not need any parameter.

### Return type

[**OAuthJWKS**](OAuthJWKS.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 公钥集 |  -  |
| **503** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## getOAuthServerMetadata

> OAuthServerMetadata getOAuthServerMetadata()

获取 OAuth 2.0 授权服务器元数据（RFC 8414）

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { GetOAuthServerMetadataRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const api = new AuthApi();

  try {
    const data = await api.getOAuthServerMetadata();
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters

This endpoint does not need any parameter.

### Return type

[**OAuthServerMetadata**](OAuthServerMetadata.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 授权服务器元数据 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## getSession

> AuthSession getSession()

获取当前 OAuth 2.0 Bearer 令牌对应的 Actor 与授权信息

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { GetSessionRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  try {
    const data = await api.getSession();
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters

This endpoint does not need any parameter.

### Return type

[**AuthSession**](AuthSession.md)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 当前登录会话 |  -  |
| **401** | 未认证 |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## inspectOAuthAuthorize

> OAuthAuthorizePrompt inspectOAuthAuthorize(clientId, redirectUri, responseType, scope, state, codeChallenge, codeChallengeMethod)

校验 OAuth 2.0 授权请求并返回同意页所需元数据

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { InspectOAuthAuthorizeRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  const body = {
    // string
    clientId: clientId_example,
    // string
    redirectUri: redirectUri_example,
    // 'code'
    responseType: responseType_example,
    // string (optional)
    scope: scope_example,
    // string (optional)
    state: state_example,
    // string (optional)
    codeChallenge: codeChallenge_example,
    // 'S256' (optional)
    codeChallengeMethod: codeChallengeMethod_example,
  } satisfies InspectOAuthAuthorizeRequest;

  try {
    const data = await api.inspectOAuthAuthorize(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **clientId** | `string` |  | [Defaults to `undefined`] |
| **redirectUri** | `string` |  | [Defaults to `undefined`] |
| **responseType** | `code` |  | [Defaults to `undefined`] [Enum: code] |
| **scope** | `string` |  | [Optional] [Defaults to `undefined`] |
| **state** | `string` |  | [Optional] [Defaults to `undefined`] |
| **codeChallenge** | `string` |  | [Optional] [Defaults to `undefined`] |
| **codeChallengeMethod** | `S256` |  | [Optional] [Defaults to `undefined`] [Enum: S256] |

### Return type

[**OAuthAuthorizePrompt**](OAuthAuthorizePrompt.md)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 授权同意页上下文 |  -  |
| **400** | 请求格式错误 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## listCLIMachineActors

> MachineActorList listCLIMachineActors()

列出当前账户可绑定的机器 Actor

只返回本人创建且本人仍为所属 Wiki 管理员的 Actor；停用的 Actor 不可授权。

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { ListCLIMachineActorsRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  try {
    const data = await api.listCLIMachineActors();
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters

This endpoint does not need any parameter.

### Return type

[**MachineActorList**](MachineActorList.md)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 本人机器 Actor |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## listCLITokens

> CLITokenList listCLITokens()

列出当前账号及其机器 Actor 的 CLI Token

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { ListCLITokensRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  try {
    const data = await api.listCLITokens();
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters

This endpoint does not need any parameter.

### Return type

[**CLITokenList**](CLITokenList.md)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 包含待兑换授权码、有效、过期和已撤销 Token 的审计目录 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## listMachineActors

> MachineActorList listMachineActors()

管理员查看当前 Wiki 的机器 Actor

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { ListMachineActorsRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  try {
    const data = await api.listMachineActors();
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters

This endpoint does not need any parameter.

### Return type

[**MachineActorList**](MachineActorList.md)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 当前 Wiki 的受管机器 Actor |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## login

> AuthResult login(loginRequest)

使用用户名或邮箱和密码登录并签发 OAuth 2.0 令牌

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { LoginOperationRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const api = new AuthApi();

  const body = {
    // LoginRequest
    loginRequest: ...,
  } satisfies LoginOperationRequest;

  try {
    const data = await api.login(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **loginRequest** | [LoginRequest](LoginRequest.md) |  | |

### Return type

[**AuthResult**](AuthResult.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 无 MFA 时返回 JWT Access Token 与 Refresh Token；启用 MFA 时返回短时 challenge_token |  -  |
| **400** | 请求格式错误 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **429** | 触发限流，需退避后重试 |  * Retry-After - 建议等待的秒数 <br>  * X-RateLimit-Limit - 当前窗口配额 <br>  * X-RateLimit-Remaining - 当前窗口剩余配额 <br>  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## logout

> logout(logoutRequest)

吊销当前 OAuth 授权会话及关联 Access/Refresh Token

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { LogoutOperationRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const api = new AuthApi();

  const body = {
    // LogoutRequest (optional)
    logoutRequest: ...,
  } satisfies LogoutOperationRequest;

  try {
    const data = await api.logout(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **logoutRequest** | [LogoutRequest](LogoutRequest.md) |  | [Optional] |

### Return type

`void` (Empty response body)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **204** | 已退出；无有效令牌时同样成功 |  -  |
| **400** | 请求格式错误 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## oauthIntrospect

> OAuthIntrospectResponse oauthIntrospect(oAuthIntrospectRequest)

OAuth 2.0 令牌自省端点（RFC 7662）

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { OauthIntrospectRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  const body = {
    // OAuthIntrospectRequest
    oAuthIntrospectRequest: ...,
  } satisfies OauthIntrospectRequest;

  try {
    const data = await api.oauthIntrospect(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **oAuthIntrospectRequest** | [OAuthIntrospectRequest](OAuthIntrospectRequest.md) |  | |

### Return type

[**OAuthIntrospectResponse**](OAuthIntrospectResponse.md)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 令牌活性与声明信息 |  -  |
| **400** | 请求格式错误 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## oauthRevoke

> OAuthRevokeResponse oauthRevoke(oAuthRevokeRequest)

OAuth 2.0 令牌吊销端点（RFC 7009）

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { OauthRevokeRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const api = new AuthApi();

  const body = {
    // OAuthRevokeRequest
    oAuthRevokeRequest: ...,
  } satisfies OauthRevokeRequest;

  try {
    const data = await api.oauthRevoke(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **oAuthRevokeRequest** | [OAuthRevokeRequest](OAuthRevokeRequest.md) |  | |

### Return type

[**OAuthRevokeResponse**](OAuthRevokeResponse.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 吊销已受理 |  -  |
| **400** | 请求格式错误 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## oauthToken

> OAuthTokenResponse oauthToken(oAuthTokenRequest)

OAuth 2.0 令牌端点（授权码兑换与刷新令牌轮换）

符合 RFC 6749 §5.1/§5.2，同时支持 application/x-www-form-urlencoded 与 application/json， 以及 HTTP Basic 或请求体传递客户端凭证。支持 authorization_code（PKCE S256）与 refresh_token（严格轮换与重放检测）。

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { OauthTokenRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const api = new AuthApi();

  const body = {
    // OAuthTokenRequest
    oAuthTokenRequest: ...,
  } satisfies OauthTokenRequest;

  try {
    const data = await api.oauthToken(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **oAuthTokenRequest** | [OAuthTokenRequest](OAuthTokenRequest.md) |  | |

### Return type

[**OAuthTokenResponse**](OAuthTokenResponse.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 签发标准 JWT Access Token 与不透明 Refresh Token |  -  |
| **400** | 请求格式错误 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **429** | 触发限流，需退避后重试 |  * Retry-After - 建议等待的秒数 <br>  * X-RateLimit-Limit - 当前窗口配额 <br>  * X-RateLimit-Remaining - 当前窗口剩余配额 <br>  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## register

> AuthResult register(registerRequest)

注册本地账号并签发 OAuth 2.0 令牌

用户名和邮箱均不区分大小写且全局唯一。每个账号会创建独立私有 Wiki， 并成为该 Wiki 的管理员；注册开关由系统管理台（system_runtime_config）在线控制。

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { RegisterOperationRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const api = new AuthApi();

  const body = {
    // RegisterRequest
    registerRequest: ...,
  } satisfies RegisterOperationRequest;

  try {
    const data = await api.register(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **registerRequest** | [RegisterRequest](RegisterRequest.md) |  | |

### Return type

[**AuthResult**](AuthResult.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **201** | 注册成功，返回 JWT Access Token 与 Refresh Token |  -  |
| **400** | 请求格式错误 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **409** | 并发冲突（含陈旧基线、幂等键冲突） |  -  |
| **429** | 触发限流，需退避后重试 |  * Retry-After - 建议等待的秒数 <br>  * X-RateLimit-Limit - 当前窗口配额 <br>  * X-RateLimit-Remaining - 当前窗口剩余配额 <br>  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## resetPassword

> resetPassword(securityTokenRequest)

一次性重置密码并撤销本人及管理的机器账号凭证

邮箱必须已经验证；已绑定 MFA 的账号必须同时提供 TOTP 或一次性恢复码。

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { ResetPasswordRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const api = new AuthApi();

  const body = {
    // SecurityTokenRequest
    securityTokenRequest: ...,
  } satisfies ResetPasswordRequest;

  try {
    const data = await api.resetPassword(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **securityTokenRequest** | [SecurityTokenRequest](SecurityTokenRequest.md) |  | |

### Return type

`void` (Empty response body)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **204** | 已重置，请重新登录 |  -  |
| **400** | 请求格式错误 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **429** | 触发限流，需退避后重试 |  * Retry-After - 建议等待的秒数 <br>  * X-RateLimit-Limit - 当前窗口配额 <br>  * X-RateLimit-Remaining - 当前窗口剩余配额 <br>  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## revokeCLIToken

> revokeCLIToken(id)

撤销当前账号的指定 CLI Token

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { RevokeCLITokenRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  const body = {
    // string
    id: 38400000-8cf0-11bd-b23e-10b96e4ef00d,
  } satisfies RevokeCLITokenRequest;

  try {
    const data = await api.revokeCLIToken(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **id** | `string` |  | [Defaults to `undefined`] |

### Return type

`void` (Empty response body)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: Not defined
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **204** | Token 已撤销；重复撤销保持成功 |  -  |
| **400** | 请求格式错误 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **404** | 资源不存在 |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## setMachineActorStatus

> MachineActor setMachineActorStatus(id, setMachineActorStatusRequest)

真人管理员启用或停用当前 Wiki 的机器 Actor

状态变化撤销全部 CLI Token 并清除授权码；重新启用须重新授权，旧凭证不会复活。

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { SetMachineActorStatusOperationRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const config = new Configuration({
    // Configure HTTP bearer authorization: oauth2Bearer
    accessToken: "YOUR BEARER TOKEN",
  });
  const api = new AuthApi(config);

  const body = {
    // string
    id: 38400000-8cf0-11bd-b23e-10b96e4ef00d,
    // SetMachineActorStatusRequest
    setMachineActorStatusRequest: ...,
  } satisfies SetMachineActorStatusOperationRequest;

  try {
    const data = await api.setMachineActorStatus(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **id** | `string` |  | [Defaults to `undefined`] |
| **setMachineActorStatusRequest** | [SetMachineActorStatusRequest](SetMachineActorStatusRequest.md) |  | |

### Return type

[**MachineActor**](MachineActor.md)

### Authorization

[oauth2Bearer](../README.md#oauth2Bearer)

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 更新后的机器 Actor |  -  |
| **400** | 请求格式错误 |  -  |
| **401** | 未认证 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **404** | 资源不存在 |  -  |
| **500** | 服务端内部错误 |  -  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## verifyEmail

> verifyEmail(securityTokenRequest)

一次性确认邮箱或变更邮箱；变更后撤销全部凭证

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { VerifyEmailRequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const api = new AuthApi();

  const body = {
    // SecurityTokenRequest
    securityTokenRequest: ...,
  } satisfies VerifyEmailRequest;

  try {
    const data = await api.verifyEmail(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **securityTokenRequest** | [SecurityTokenRequest](SecurityTokenRequest.md) |  | |

### Return type

`void` (Empty response body)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **204** | 邮箱已确认 |  -  |
| **400** | 请求格式错误 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **409** | 并发冲突（含陈旧基线、幂等键冲突） |  -  |
| **429** | 触发限流，需退避后重试 |  * Retry-After - 建议等待的秒数 <br>  * X-RateLimit-Limit - 当前窗口配额 <br>  * X-RateLimit-Remaining - 当前窗口剩余配额 <br>  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


## verifyMFA

> AuthResult verifyMFA(securityTokenRequest)

消费密码验证后签发的 MFA challenge 并建立会话

### Example

```ts
import {
  Configuration,
  AuthApi,
} from '';
import type { VerifyMFARequest } from '';

async function example() {
  console.log("🚀 Testing  SDK...");
  const api = new AuthApi();

  const body = {
    // SecurityTokenRequest
    securityTokenRequest: ...,
  } satisfies VerifyMFARequest;

  try {
    const data = await api.verifyMFA(body);
    console.log(data);
  } catch (error) {
    console.error(error);
  }
}

// Run the test
example().catch(console.error);
```

### Parameters


| Name | Type | Description  | Notes |
|------------- | ------------- | ------------- | -------------|
| **securityTokenRequest** | [SecurityTokenRequest](SecurityTokenRequest.md) |  | |

### Return type

[**AuthResult**](AuthResult.md)

### Authorization

No authorization required

### HTTP request headers

- **Content-Type**: `application/json`
- **Accept**: `application/json`


### HTTP response details
| Status code | Description | Response headers |
|-------------|-------------|------------------|
| **200** | 已验证，设置会话 |  -  |
| **400** | 请求格式错误 |  -  |
| **403** | 无操作权限或浏览器写请求来源不受信任。 非安全方法统一使用 Go CrossOriginProtection 校验浏览器来源；优先检查 Sec-Fetch-Site，缺失时比较 Origin 与 Host。无来源头的 CLI/服务端调用 继续执行原有认证和授权。  |  -  |
| **429** | 触发限流，需退避后重试 |  * Retry-After - 建议等待的秒数 <br>  * X-RateLimit-Limit - 当前窗口配额 <br>  * X-RateLimit-Remaining - 当前窗口剩余配额 <br>  |

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)

