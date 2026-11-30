
# ImportAICallDiagnostic

AI 导入模型调用诊断；只暴露 Prompt 版本、用量、耗时和稳定错误码，不包含渲染 Prompt、来源正文、图片、密钥或原始模型输出。

## Properties

Name | Type
------------ | -------------
`id` | string
`importRunId` | string
`provider` | string
`model` | string
`promptKey` | string
`promptVersion` | number
`attemptCount` | number
`inputTokens` | number
`outputTokens` | number
`latencyMs` | number
`status` | string
`errorCode` | string
`createdAt` | Date

## Example

```typescript
import type { ImportAICallDiagnostic } from ''

// TODO: Update the object below with actual values
const example = {
  "id": null,
  "importRunId": null,
  "provider": null,
  "model": null,
  "promptKey": null,
  "promptVersion": null,
  "attemptCount": null,
  "inputTokens": null,
  "outputTokens": null,
  "latencyMs": null,
  "status": null,
  "errorCode": null,
  "createdAt": null,
} satisfies ImportAICallDiagnostic

console.log(example)

// Convert the instance to a JSON string
const exampleJSON: string = JSON.stringify(example)
console.log(exampleJSON)

// Parse the JSON string back to an object
const exampleParsed = JSON.parse(exampleJSON) as ImportAICallDiagnostic
console.log(exampleParsed)
```

[[Back to top]](#) [[Back to API list]](../README.md#api-endpoints) [[Back to Model list]](../README.md#models) [[Back to README]](../README.md)


