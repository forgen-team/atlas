import { BaseEntity, Column, Entity, JoinColumn, ManyToOne, OneToOne, PrimaryColumn, PrimaryGeneratedColumn } from 'typeorm'
import { User } from './user.entity'
import { Shipment } from './shipment.entity'

@Entity()
export class OrderItem extends BaseEntity {
  @PrimaryColumn()
  orderId: number

  @PrimaryColumn()
  sku: string

  @Column({ type: 'int' })
  quantity: number
}

@Entity({ name: 'orders' })
export class Order extends BaseEntity {
  @PrimaryGeneratedColumn()
  id: number

  @Column({ name: 'user_id' })
  userId: string

  @ManyToOne(() => User, (u) => u.orders, { nullable: false })
  @JoinColumn({ name: 'user_id' })
  user: User

  @OneToOne(() => Shipment)
  @JoinColumn()
  shipment: Shipment

  @Column({ nullable: true })
  note: string
}
